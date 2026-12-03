package app

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/z-chenhao/assistant/internal/automation"
	"github.com/z-chenhao/assistant/internal/connectedapps"
	"github.com/z-chenhao/assistant/internal/interaction/web"
	"github.com/z-chenhao/assistant/internal/plugin/dailybrief/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type dailyBriefCache struct {
	run    sync.Mutex
	latest atomic.Pointer[briefSnapshot]
}

type briefSnapshot struct {
	grant, date string
	graph       rsi.Status
	expires     time.Time
	report      automation.DailyBriefReport
}

func briefWindow(date, zone string) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, time.Time{}, connectedapps.ErrInvalid
	}
	wall, err := time.Parse(time.DateOnly, date)
	if err != nil || wall.Year() < 1 || wall.Year() == 9999 {
		return time.Time{}, time.Time{}, connectedapps.ErrInvalid
	}
	start, end := briefDayBoundary(wall, loc), briefDayBoundary(wall.AddDate(0, 0, 1), loc)
	if start.IsZero() || end.IsZero() || start.Format(time.DateOnly) != date || !end.After(start) {
		return time.Time{}, time.Time{}, connectedapps.ErrInvalid
	}
	return start, end, nil
}

// Walk the nearby offset intervals in chronological order. If a transition
// skips midnight, the first instant of the local date is the transition itself.
func briefDayBoundary(wall time.Time, loc *time.Location) time.Time {
	for at := wall.Add(-36 * time.Hour).In(loc); at.Before(wall.Add(36 * time.Hour)); {
		_, offset := at.Zone()
		_, next := at.ZoneBounds()
		candidate := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		if candidate.Before(at) {
			candidate = at
		}
		if next.IsZero() || candidate.Before(next) {
			return candidate
		}
		at = next.In(loc)
	}
	return time.Time{}
}

func (a *App) dailyBriefGraph(ctx context.Context) (rsi.Status, error) {
	if a.prepareFeaturePlugins != nil {
		if err := a.prepareFeaturePlugins(ctx); err != nil {
			return rsi.Status{}, err
		}
	}
	host := a.Plugins()
	graph, err := host.Store.Status(ctx)
	if err != nil {
		return graph, err
	}
	if graph.Stopped || graph.Revision == "" {
		return graph, rsi.ErrRevoked
	}
	if err = host.Store.CheckGraph(ctx, graph.Revision); err != nil {
		return graph, err
	}
	_, err = host.ServiceInstance(ctx, graph.Revision, contract.Compose)
	return graph, err
}

func (a *App) briefOwnerMatches(ctx context.Context, grant connectedapps.DailyBriefGrant) bool {
	owner, epoch, err := a.store.DailyBriefOwner(ctx)
	return err == nil && grant.Owner == owner && grant.Privacy == epoch
}

func (a *App) briefFence(ctx context.Context, grant connectedapps.DailyBriefGrant, graph rsi.Status) error {
	if !a.briefOwnerMatches(ctx, grant) || a.CheckChannel(ctx, "web", web.Subject, web.Destination) != nil {
		return connectedapps.ErrDenied
	}
	state, err := a.connectedApps.State(ctx)
	if err != nil {
		return err
	}
	if state.DailyBrief == nil || *state.DailyBrief != grant {
		return connectedapps.ErrDenied
	}
	control := a.Plugins().Store
	current, err := control.Status(ctx)
	if err != nil {
		return err
	}
	if current != graph {
		return rsi.ErrRevoked
	}
	return control.CheckGraph(ctx, graph.Revision)
}

func (a *App) ConfigureDailyBrief(ctx context.Context, revision int64, cal, inbox, zone string, stop bool) error {
	var grant *connectedapps.DailyBriefGrant
	if !stop {
		if _, err := a.dailyBriefGraph(ctx); err != nil {
			return connectedapps.ErrUnavailable
		}
		owner, privacy, err := a.store.DailyBriefOwner(ctx)
		if err != nil {
			return err
		}
		grant = &connectedapps.DailyBriefGrant{Owner: owner, Privacy: privacy, Zone: zone}
	}
	previous := a.dailyBriefCache.latest.Load()
	if err := a.connectedApps.SetDailyBriefGrant(ctx, revision, grant, cal, inbox); err != nil {
		return err
	}
	a.dailyBriefCache.latest.CompareAndSwap(previous, nil)
	return nil
}

func (a *App) DailyBrief(ctx context.Context, date string) (automation.DailyBriefView, error) {
	view := automation.DailyBriefView{Zone: "UTC"}
	state, err := a.connectedApps.State(ctx)
	if err != nil {
		return view, err
	}
	view.Revision = state.Revision
	for _, c := range state.Connections {
		if c.Status != "active" || c.Public || c.AccountID == "" {
			continue
		}
		label := c.Alias
		if label == "" {
			label = c.Name
		}
		option := automation.BriefAccount{ID: c.ID, Label: label}
		switch c.Toolkit {
		case "googlecalendar":
			view.Calendars = append(view.Calendars, option)
		case "gmail":
			view.Mailboxes = append(view.Mailboxes, option)
		}
	}
	if g := state.DailyBrief; g != nil {
		view.Grant, view.Calendar, view.Mail, view.Zone = g.ID, g.Calendar.ID, g.Mail.ID, g.Zone
		view.Revoked = !a.briefOwnerMatches(ctx, *g)
		view.CalendarMissing = g.Calendar.ID != "" && !hasBriefAccount(view.Calendars, g.Calendar.ID)
		view.MailMissing = g.Mail.ID != "" && !hasBriefAccount(view.Mailboxes, g.Mail.ID)
	}
	loc, err := time.LoadLocation(view.Zone)
	if err != nil {
		return view, err
	}
	view.Date = time.Now().In(loc).Format(time.DateOnly)
	if date != "" {
		if _, _, err = briefWindow(date, view.Zone); err != nil {
			return view, err
		}
		view.Date = date
	}
	graph, err := a.dailyBriefGraph(ctx)
	view.Available = err == nil
	latest := a.dailyBriefCache.latest.Load()
	if latest == nil {
		return view, nil
	}
	if !view.Available || view.Revoked || latest.grant != view.Grant || latest.graph != graph || !time.Now().Before(latest.expires) {
		a.dailyBriefCache.latest.CompareAndSwap(latest, nil)
		return view, nil
	}
	if date == "" || date == latest.date {
		view.Date = latest.date
		view.Report, err = a.visibleBriefReport(ctx, *state.DailyBrief, graph, latest.report)
		if err == nil && (view.Report.Calendar != latest.report.Calendar || view.Report.Mail != latest.report.Mail) {
			redacted := *latest
			redacted.report = *view.Report
			a.dailyBriefCache.latest.CompareAndSwap(latest, &redacted)
		}
	}
	return view, err
}

func hasBriefAccount(options []automation.BriefAccount, id string) bool {
	for _, choice := range options {
		if choice.ID == id {
			return true
		}
	}
	return false
}

func (a *App) GenerateDailyBrief(ctx context.Context, grantID, date string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cache := &a.dailyBriefCache
	cache.run.Lock()
	defer cache.run.Unlock()
	state, err := a.connectedApps.State(ctx)
	if err != nil {
		return err
	}
	if state.DailyBrief == nil || state.DailyBrief.ID != grantID {
		return connectedapps.ErrConflict
	}
	grant := *state.DailyBrief
	start, end, err := briefWindow(date, grant.Zone)
	if err != nil {
		return err
	}
	if !a.briefOwnerMatches(ctx, grant) {
		return connectedapps.ErrDenied
	}
	graph, err := a.dailyBriefGraph(ctx)
	if err != nil {
		return connectedapps.ErrUnavailable
	}
	if prev := cache.latest.Load(); prev != nil && prev.grant == grantID && prev.date == date && prev.graph == graph && time.Now().Before(prev.expires) {
		view, err := a.visibleBriefReport(ctx, grant, graph, prev.report)
		if err != nil {
			return err
		}
		if view.Calendar != automation.BriefUnavailable && view.Mail != automation.BriefUnavailable {
			return nil
		}
	}
	report, err := a.composeDailyBrief(ctx, grant, graph, start, end)
	if err != nil {
		return err
	}
	visible, err := a.visibleBriefReport(ctx, grant, graph, report)
	if err != nil {
		return err
	}
	cache.latest.Store(&briefSnapshot{grant: grantID, date: date, graph: graph, expires: time.Now().Add(15 * time.Minute), report: *visible})
	return nil
}

func (a *App) visibleBriefReport(ctx context.Context, grant connectedapps.DailyBriefGrant, graph rsi.Status, report automation.DailyBriefReport) (*automation.DailyBriefReport, error) {
	fence := func(ctx context.Context) error { return a.briefFence(ctx, grant, graph) }
	calChecked := report.Calendar == automation.BriefReady || report.Calendar == automation.BriefEmpty
	mailChecked := report.Mail == automation.BriefReady || report.Mail == automation.BriefEmpty
	calActive := calChecked && a.briefSourceCurrent(ctx, grant, connectedapps.BriefCalendar, fence)
	mailActive := mailChecked && a.briefSourceCurrent(ctx, grant, connectedapps.BriefGmail, fence)
	calPinned, mailPinned, err := a.connectedApps.CheckDailyBriefPins(ctx, grant)
	if err != nil {
		return nil, err
	}
	if calChecked && !(calActive && calPinned) {
		report.Calendar = automation.BriefUnavailable
		report.CalendarLimited = false
		report.Meetings = nil
		report.Decisions = append([]automation.BriefDecision(nil), report.Decisions...)
		for i := range report.Decisions {
			report.Decisions[i].Meeting = nil
		}
	}
	if mailChecked && !(mailActive && mailPinned) {
		report.Mail = automation.BriefUnavailable
		report.MailLimited = false
		report.Decisions = nil
	}
	if err := fence(ctx); err != nil {
		return nil, err
	}
	return &report, nil
}

func (a *App) briefSourceCurrent(ctx context.Context, grant connectedapps.DailyBriefGrant, source connectedapps.BriefSource, fence func(context.Context) error) bool {
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return a.connectedApps.CheckDailyBriefSource(bounded, grant, source, fence) == nil
}

func (a *App) composeDailyBrief(ctx context.Context, grant connectedapps.DailyBriefGrant, graph rsi.Status, start, end time.Time) (automation.DailyBriefReport, error) {
	report := automation.DailyBriefReport{Calendar: automation.BriefUnselected, Mail: automation.BriefUnselected}
	fence := func(ctx context.Context) error { return a.briefFence(ctx, grant, graph) }
	var meetings, messages []connectedapps.BriefEvidence
	if grant.Calendar.ID != "" {
		bounded, cancel := context.WithTimeout(ctx, 8*time.Second)
		rows, limited, err := a.connectedApps.ReadBriefCalendar(bounded, grant, start, end, fence)
		cancel()
		report.Calendar = automation.BriefUnavailable
		if err == nil {
			report.Calendar = automation.BriefEmpty
			report.CalendarLimited = limited
			for _, row := range rows {
				if link := safeCalendarLink(row.Link); link != "" {
					row.Link = link
					meetings = append(meetings, row)
				} else {
					report.CalendarLimited = true
				}
			}
		}
	}
	if grant.Mail.ID != "" {
		bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
		rows, limited, err := a.connectedApps.ReadBriefMail(bounded, grant, start, end, fence)
		cancel()
		report.Mail = automation.BriefUnavailable
		if err == nil {
			messages, report.Mail, report.MailLimited = rows, automation.BriefEmpty, limited
		}
	}
	// A source that stopped authorizing the operation after its content read
	// must not supply any facts to the policy or the owner's workspace.
	checked, err := a.visibleBriefReport(ctx, grant, graph, report)
	if err != nil {
		return report, err
	}
	if checked.Calendar == automation.BriefUnavailable {
		meetings = nil
	}
	if checked.Mail == automation.BriefUnavailable {
		messages = nil
	}
	report = *checked
	input, err := json.Marshal(contract.Input{Meetings: briefPolicySources(meetings), Mail: briefPolicySources(messages)})
	if err != nil {
		return report, err
	}
	raw, err := a.Plugins().ReadService(ctx, graph.Revision, contract.Compose, input, nil)
	if err != nil {
		return report, err
	}
	var composed contract.Brief
	if err = rsiplugin.DecodeResult(raw, &composed); err != nil {
		return report, err
	}
	if err = attachBriefEvidence(&report, composed, meetings, messages, start.Location()); err != nil {
		return report, err
	}
	report.Generated = time.Now().In(start.Location()).Format("2006-01-02 15:04 MST")
	return report, nil
}

func briefPolicySources(rows []connectedapps.BriefEvidence) []contract.Source {
	input := make([]contract.Source, 0, len(rows))
	for _, row := range rows {
		input = append(input, contract.Source{Title: row.Title, Time: row.Time.UnixMilli()})
	}
	return input
}

func attachBriefEvidence(report *automation.DailyBriefReport, composed contract.Brief, meetings, mail []connectedapps.BriefEvidence, loc *time.Location) error {
	if len(composed.Meetings) != len(meetings) {
		return rsi.ErrInvalid
	}
	item := func(row connectedapps.BriefEvidence) automation.BriefItem {
		at := row.Time.In(loc)
		return automation.BriefItem{Title: row.Title, Link: row.Link, Time: at.Format("15:04 MST"), DateTime: at.Format(time.RFC3339)}
	}
	seen := make(map[int]bool, len(meetings))
	for _, index := range composed.Meetings {
		if index < 0 || index >= len(meetings) || seen[index] {
			return rsi.ErrInvalid
		}
		seen[index] = true
		report.Meetings = append(report.Meetings, item(meetings[index]))
	}
	clear(seen)
	for _, choice := range composed.Decisions {
		if choice.Mail < 0 || choice.Mail >= len(mail) || seen[choice.Mail] || choice.Meeting < -1 || choice.Meeting >= len(meetings) {
			return rsi.ErrInvalid
		}
		seen[choice.Mail] = true
		row := automation.BriefDecision{BriefItem: item(mail[choice.Mail]), Reason: choice.Reason}
		if choice.Meeting >= 0 {
			related := item(meetings[choice.Meeting])
			row.Meeting = &related
		}
		report.Decisions = append(report.Decisions, row)
	}
	if len(report.Meetings) > 0 {
		report.Calendar = automation.BriefReady
	}
	if len(report.Decisions) > 0 {
		report.Mail = automation.BriefReady
	}
	return nil
}
