package connectedapps

import (
	"context"
	"crypto/rand"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/z-chenhao/assistant/internal/connector/composio"
)

type DailyBriefGrant struct {
	ID       string    `json:"grant_id"`
	Owner    string    `json:"owner"`
	Privacy  int64     `json:"privacy_epoch"`
	Calendar SourcePin `json:"calendar"`
	Mail     SourcePin `json:"mail"`
	Zone     string    `json:"zone"`
}

type BriefSource uint8

const (
	BriefCalendar BriefSource = iota
	BriefGmail
)

type BriefEvidence struct {
	Title string
	Link  string
	Time  time.Time
}

func (s *Service) SetDailyBriefGrant(ctx context.Context, revision int64, grant *DailyBriefGrant, calendar, inbox string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.State(ctx)
	if err != nil {
		return err
	}
	if st.Revision != revision {
		return ErrConflict
	}
	if grant == nil {
		if st.DailyBrief == nil {
			return nil
		}
		st.DailyBrief = nil
		return s.Store.SaveApps(ctx, st, revision)
	}
	if grant.Owner == "" || grant.Zone == "" || grant.Zone == "Local" || len(grant.Zone) > 100 || calendar == "" && inbox == "" {
		return ErrInvalid
	}
	if _, err = time.LoadLocation(grant.Zone); err != nil {
		return ErrInvalid
	}
	configured := DailyBriefGrant{ID: rand.Text(), Zone: grant.Zone, Owner: grant.Owner, Privacy: grant.Privacy}
	if calendar != "" {
		if configured.Calendar, err = pinSource(st, calendar, "googlecalendar"); err != nil {
			return err
		}
	}
	if inbox != "" {
		if configured.Mail, err = pinSource(st, inbox, "gmail"); err != nil {
			return err
		}
	}
	st.DailyBrief = &configured
	return s.Store.SaveApps(ctx, st, revision)
}

func (s *Service) withBriefAccount(ctx context.Context, grant DailyBriefGrant, source BriefSource, fence func(context.Context) error, read func(composio.Client, string, string) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, err := s.State(ctx)
	if err != nil {
		return err
	}
	if st.DailyBrief == nil || *st.DailyBrief != grant {
		return ErrDenied
	}
	var pin SourcePin
	var toolkit string
	switch source {
	case BriefCalendar:
		pin, toolkit = grant.Calendar, "googlecalendar"
	case BriefGmail:
		pin, toolkit = grant.Mail, "gmail"
	default:
		return ErrInvalid
	}
	account, err := resolveSourcePin(st, pin, toolkit)
	if err != nil {
		return err
	}
	if err = fence(ctx); err != nil {
		return err
	}
	client := s.client(st)
	if err = checkExecutionAccount(ctx, client, st, account); err != nil {
		return err
	}
	latest, err := s.State(ctx)
	if err != nil {
		return err
	}
	if latest.Revision != st.Revision {
		return ErrDenied
	}
	if err = fence(ctx); err != nil || read == nil {
		return err
	}
	return read(client, st.UserID, account.AccountID)
}

func (s *Service) CheckDailyBriefSource(ctx context.Context, grant DailyBriefGrant, source BriefSource, fence func(context.Context) error) error {
	return s.withBriefAccount(ctx, grant, source, fence, nil)
}

func (s *Service) CheckDailyBriefPins(ctx context.Context, grant DailyBriefGrant) (bool, bool, error) {
	st, err := s.State(ctx)
	if err != nil {
		return false, false, err
	}
	if st.DailyBrief == nil || *st.DailyBrief != grant {
		return false, false, ErrDenied
	}
	_, cal := resolveSourcePin(st, grant.Calendar, "googlecalendar")
	_, mail := resolveSourcePin(st, grant.Mail, "gmail")
	return cal == nil, mail == nil, nil
}

func (s *Service) ReadBriefCalendar(ctx context.Context, grant DailyBriefGrant, start, end time.Time, fence func(context.Context) error) ([]BriefEvidence, bool, error) {
	var rows []composio.CalendarEvent
	var limited bool
	err := s.withBriefAccount(ctx, grant, BriefCalendar, fence, func(client composio.Client, user, account string) error {
		var err error
		rows, limited, err = client.BriefEvents(ctx, user, account, start, end)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	if len(rows) > 20 {
		return nil, false, ErrInvalid
	}
	items := make([]BriefEvidence, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		at := row.Start.DateTime
		if row.Status == "cancelled" || at.Before(start) || !at.Before(end) {
			continue
		}
		if row.ID == "" || row.Link == "" || !usableTitle(row.Title) {
			limited = true
			continue
		}
		if !seen[row.ID] {
			seen[row.ID] = true
			items = append(items, BriefEvidence{Title: row.Title, Link: row.Link, Time: at})
		}
	}
	return items, limited, nil
}

func (s *Service) ReadBriefMail(ctx context.Context, grant DailyBriefGrant, start, end time.Time, fence func(context.Context) error) ([]BriefEvidence, bool, error) {
	var refs []composio.BriefMailRef
	var limited bool
	read := func(fn func(composio.Client, string, string) error) error {
		return s.withBriefAccount(ctx, grant, BriefGmail, fence, fn)
	}
	err := read(func(client composio.Client, user, account string) error {
		var err error
		refs, limited, err = client.BriefMailRefs(ctx, user, account, start, end)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	if len(refs) > 10 {
		return nil, false, ErrInvalid
	}
	items := make([]BriefEvidence, 0, len(refs))
	seen := make(map[composio.BriefMailRef]bool, len(refs))
	for _, ref := range refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		var row composio.BriefMail
		if err = read(func(client composio.Client, user, account string) error {
			var err error
			row, err = client.BriefMailMetadata(ctx, user, account, ref)
			return err
		}); err != nil {
			return nil, false, err
		}
		at := time.UnixMilli(row.Received)
		if at.Before(start) || !at.Before(end) || slices.ContainsFunc(row.Labels, outgoingMail) {
			continue
		}
		for _, header := range row.Payload.Headers {
			if strings.EqualFold(header.Name, "Subject") {
				if usableTitle(header.Value) {
					items = append(items, BriefEvidence{Title: header.Value, Time: at, Link: ref.Thread})
				} else if strings.TrimSpace(header.Value) != "" {
					limited = true
				}
				break
			}
		}
	}
	if len(items) == 0 {
		return items, limited, nil
	}
	var address string
	if err = read(func(client composio.Client, user, account string) error {
		var err error
		address, err = mailboxAddress(ctx, client, user, account)
		return err
	}); err != nil {
		return nil, false, err
	}
	base := "https://mail.google.com/mail/u/" + url.PathEscape(address) + "/#all/"
	for i := range items {
		items[i].Link = base + items[i].Link
	}
	return items, limited, nil
}

func outgoingMail(label string) bool {
	switch label {
	case "SENT", "DRAFT", "SPAM", "TRASH", "CHAT":
		return true
	default:
		return false
	}
}
