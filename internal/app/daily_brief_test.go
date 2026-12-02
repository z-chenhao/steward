package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/config"
	"github.com/z-chenhao/assistant/internal/connectedapps"
	"github.com/z-chenhao/assistant/internal/connector/composio"
	"github.com/z-chenhao/assistant/internal/interaction/web"
	secretmemory "github.com/z-chenhao/assistant/internal/llm/memory"
	"github.com/z-chenhao/assistant/internal/memory"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/rsi/builtin"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

const briefTestPath = "/tasks/automation/daily-brief"
const briefTestDate = "2026-11-01"

func TestDailyBriefWindow(t *testing.T) {
	for _, test := range []struct {
		date, zone, start string
		hours             time.Duration
	}{
		{"2026-03-08", "America/New_York", "2026-03-08T00:00:00-05:00", 23},
		{"2026-11-01", "America/New_York", "2026-11-01T00:00:00-04:00", 25},
		{"2018-11-04", "America/Sao_Paulo", "2018-11-04T01:00:00-02:00", 23},
		{"2011-12-29", "Pacific/Apia", "2011-12-29T00:00:00-10:00", 24},
	} {
		start, end, err := briefWindow(test.date, test.zone)
		if err != nil || start.Format(time.RFC3339) != test.start || end.Sub(start) != test.hours*time.Hour {
			t.Errorf("%s %s: %v %v %v", test.date, test.zone, start, end, err)
		}
	}
	for _, date := range []string{"2011-12-30", "2026-02-30", "2026-1-1", ""} {
		if _, _, err := briefWindow(date, "Pacific/Apia"); err == nil {
			t.Errorf("invalid civil date accepted: %q", date)
		}
	}
}

type dailyBriefPeer struct {
	calReads, mailLists, mailMeta, mailProfile atomic.Int32
	calChecks, mailChecks                      atomic.Int32
	mailRevoked, revokeOnList                  atomic.Bool
}

func (p *dailyBriefPeer) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if r.Header.Get("x-api-key") != "brief-project" {
		t.Error("peer did not receive the named project credential")
	}
	w.Header().Set("Content-Type", "application/json")
	if id, ok := strings.CutPrefix(r.URL.Path, "/connected_accounts/"); ok {
		toolkit, status := "googlecalendar", "ACTIVE"
		switch id {
		case "ca_brief_cal":
			p.calChecks.Add(1)
		case "ca_brief_mail":
			p.mailChecks.Add(1)
			toolkit = "gmail"
			if p.mailRevoked.Load() {
				status = "REVOKED"
			}
		default:
			t.Errorf("account outside the explicit grants: %q", id)
			w.WriteHeader(403)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "user_id": "brief-owner", "status": status, "toolkit": map[string]string{"slug": toolkit}})
		return
	}
	var body struct {
		Endpoint, Method string
		Account          string `json:"connected_account_id"`
		User             string `json:"user_id"`
	}
	if r.Method != "POST" || r.URL.Path != "/tools/execute/proxy" || json.NewDecoder(r.Body).Decode(&body) != nil || body.User != "brief-owner" || body.Method != "GET" {
		t.Error("unexpected peer operation")
		w.WriteHeader(400)
		return
	}
	u, err := url.Parse(body.Endpoint)
	if err != nil {
		t.Error(err)
		w.WriteHeader(400)
		return
	}
	q := u.Query()
	if u.Scheme != "https" || (u.Host == "www.googleapis.com" && body.Account != "ca_brief_cal") || (u.Host == "gmail.googleapis.com" && body.Account != "ca_brief_mail") {
		t.Errorf("endpoint and account mismatch: %s %s", u, body.Account)
	}
	start, _ := time.Parse(time.RFC3339, "2026-11-01T00:00:00-04:00")
	end, _ := time.Parse(time.RFC3339, "2026-11-02T00:00:00-05:00")
	const calPath = "/calendar/v3/calendars/primary/events"
	const mailPath = "/gmail/v1/users/me/messages"
	var data any
	switch {
	case u.Host == "www.googleapis.com" && u.Path == calPath:
		p.calReads.Add(1)
		if q.Get("maxResults") != "20" || q.Get("eventTypes") != "default" || q.Get("fields") != "nextPageToken,items(id,summary,htmlLink,status,start/dateTime)" {
			t.Errorf("calendar read exceeded its allowed fields or bound: %s", u)
		}
		items := []any{}
		if q.Get("timeMin") == start.Format(time.RFC3339) {
			if q.Get("timeMax") != end.Format(time.RFC3339) {
				t.Errorf("incorrect DST window: %s", u)
			}
			event := func(id, title, date, status string) any {
				return map[string]any{"id": id, "summary": title, "status": status, "htmlLink": "https://calendar.google.com/calendar/event?eid=" + id, "start": map[string]string{"dateTime": date}}
			}
			items = []any{
				event("release", "Release review", "2026-11-01T14:00:00-05:00", "confirmed"),
				event("standup", "Standup", "2026-11-01T09:00:00-05:00", "confirmed"),
				event("outside", "Wrong date calendar item", end.Format(time.RFC3339), "confirmed"),
				event("cancelled", "Cancelled calendar item", "2026-11-01T08:00:00-05:00", "cancelled"),
			}
		} else if q.Get("timeMin") != end.Format(time.RFC3339) && q.Get("timeMin") != "2026-11-03T00:00:00-05:00" {
			t.Errorf("unexpected calendar day: %s", u)
		}
		rows := map[string]any{"items": items}
		if q.Get("timeMin") == "2026-11-03T00:00:00-05:00" {
			rows["nextPageToken"] = "calendar-next"
		}
		data = rows
	case u.Host == "gmail.googleapis.com" && u.Path == mailPath:
		p.mailLists.Add(1)
		if q.Get("maxResults") != "10" || q.Get("fields") != "nextPageToken,messages(id,threadId)" {
			t.Errorf("mail list exceeded its allowed fields or bound: %s", u)
		}
		refs := []composio.BriefMailRef{}
		if q.Get("q") == fmt.Sprintf("after:%d before:%d -in:sent -in:drafts -in:spam -in:trash -in:chats", start.Unix()-1, end.Unix()) {
			for _, suffix := range []string{"1", "2", "3", "4", "5", "6", "1"} {
				refs = append(refs, composio.BriefMailRef{ID: "a" + suffix, Thread: "aa" + suffix})
			}
		}
		if p.revokeOnList.Swap(false) {
			p.mailRevoked.Store(true)
		}
		data = map[string]any{"messages": refs}
	case u.Host == "gmail.googleapis.com" && strings.HasPrefix(u.Path, mailPath+"/"):
		p.mailMeta.Add(1)
		if p.mailRevoked.Load() || q.Get("format") != "metadata" || q.Get("metadataHeaders") != "Subject" || q.Get("fields") != "id,threadId,internalDate,labelIds,payload/headers" {
			t.Errorf("mail metadata escaped authorization: %s", u)
		}
		id := strings.TrimPrefix(u.Path, mailPath+"/")
		at, labels := start.Add(2*time.Hour), []string{"INBOX"}
		title := map[string]string{"a1": "Decision needed: Release review", "a2": "FYI digest", "a3": "Who can attend?", "a4": "Wrong date mail?", "a5": "Outgoing mail?", "a6": "Awaiting input: roadmap"}[id]
		switch id {
		case "a3": // The inclusive first millisecond also covers archived incoming mail.
			at, labels = start, []string{}
		case "a4":
			at = end
		case "a5":
			labels = []string{"INBOX", "SENT"}
		}
		data = map[string]any{"id": id, "threadId": "a" + id, "internalDate": fmt.Sprint(at.UnixMilli()), "labelIds": labels,
			"payload": map[string]any{"headers": []map[string]string{{"name": "Subject", "value": title}}}}
	case u.Host == "gmail.googleapis.com" && u.Path == "/gmail/v1/users/me/profile":
		p.mailProfile.Add(1)
		if p.mailRevoked.Load() || q.Get("fields") != "emailAddress" {
			t.Errorf("invalid Gmail profile scope: %s", u)
		}
		data = map[string]string{"emailAddress": "brief-owner@example.test"}
	default:
		t.Errorf("unexpected upstream request: %s", u)
		w.WriteHeader(500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "status": 200})
}

func TestDailyBriefProductionWorkbenchAndRevocation(t *testing.T) {
	carrier := os.Getenv("STEWARD_TEST_APP_DEFAULT_BUNDLE")
	if carrier == "" {
		t.Skip("requires production package inventory")
	}
	carrier, err := filepath.Abs(carrier)
	if err != nil {
		t.Fatal(err)
	}
	directories, err := builtin.ShippedDirectories(carrier)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root := t.TempDir()
	cfg, err := config.Load("", func(key string) (string, bool) { return root, key == "STEWARD_DATA_ROOT" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Memory = &memory.Config{EncryptionKeyRef: "brief-memory"}
	secrets := secretmemory.New()
	for ref, value := range map[string]string{"credential:brief-peer": "brief-project", "brief-memory": strings.Repeat("a", 32)} {
		if err = secrets.Put(ctx, ref, []byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	a, err := open(ctx, cfg, "", secrets, true)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.runtimeRuns().ConfigureMemory(a.memory, memory.Vault{Secrets: secrets, Ref: cfg.Memory.EncryptionKeyRef})
	host := a.Plugins()
	host.Catalog.Launcher = carrier
	a.prepareFeaturePlugins = func(ctx context.Context) error {
		w, err := prepareWebDefault(ctx, host, cfg, directories.Extract)
		if err != nil {
			return err
		}
		return builtin.EnsureDefault(ctx, host, directories, w)
	}
	if err = a.prepareFeaturePlugins(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := a.connectedApps.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state.UserID, state.KeyRef = "brief-owner", "credential:brief-peer"
	state.Connections = []connectedapps.Connection{
		{ID: "brief-cal", Name: "Google Calendar", Alias: "Work", Status: "active", Toolkit: "googlecalendar", AccountID: "ca_brief_cal"},
		{ID: "brief-mail", Name: "Gmail", Alias: "Work", Status: "active", Toolkit: "gmail", AccountID: "ca_brief_mail"},
		{ID: "other-mail", Name: "Gmail", Alias: "Other", Status: "active", Toolkit: "gmail", AccountID: "ca_other"},
	}
	if err = a.store.SaveApps(ctx, state, state.Revision); err != nil {
		t.Fatal(err)
	}
	peer := &dailyBriefPeer{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { peer.serve(t, w, r) }))
	defer upstream.Close()
	a.connectedApps.Client = composio.Client{Endpoint: upstream.URL}
	server := httptest.NewServer(&web.Server{Core: a, Tasks: a.store.TaskReader(), Schedules: a, WebWorkbench: a.readWebWorkbench})
	defer server.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, want int) string {
		t.Helper()
		res, err := client.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		return briefResponse(t, res, want)
	}
	post := func(form url.Values, want int) string {
		t.Helper()
		res, err := client.PostForm(server.URL+briefTestPath, form)
		if err != nil {
			t.Fatal(err)
		}
		return briefResponse(t, res, want)
	}
	get(briefTestPath, 403)
	if _, err = a.BindChannel(ctx, "web", web.Subject, web.Destination, true, 0); err != nil {
		t.Fatal(err)
	}
	current := func() connectedapps.State {
		t.Helper()
		state, err := a.connectedApps.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	configure := func(cal, mail string) {
		t.Helper()
		post(url.Values{"action": {"authorize"}, "calendar": {cal}, "mail": {mail}, "zone": {"America/New_York"}, "revision": {fmt.Sprint(current().Revision)}}, 303)
	}
	generate := func(grant, date string, want int) {
		t.Helper()
		post(url.Values{"action": {"generate"}, "date": {date}, "grant": {grant}}, want)
	}
	evidence := os.Getenv("STEWARD_DAILY_BRIEF_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	driver := exec.Command("node", "../../guest-browser/daily-brief.mjs", server.URL, evidence)
	if _, err = os.Stat("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"); err == nil {
		driver.Env = append(os.Environ(), "STEWARD_BROWSER_EXECUTABLE=/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	if output, err := driver.CombinedOutput(); err != nil {
		t.Fatal(string(output), err)
	}
	if peer.calReads.Load() != 1 || peer.mailLists.Load() != 1 || peer.mailMeta.Load() != 6 || peer.mailProfile.Load() != 1 {
		t.Fatal("duplicate, missing, or unbounded content reads after browser replay")
	}
	grant := current().DailyBrief.ID
	page := briefTestPath + "?date=" + briefTestDate
	assertBriefText(t, get(page, 200), []string{"Release review", "Who can attend?"}, []string{"Wrong date", "Outgoing mail?", "Cancelled calendar item", "FYI digest", "Awaiting input: roadmap"})

	initial, err := host.Store.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	verifyBriefUpgrade(t, a, host, initial.Revision, func(upgraded bool) {
		assertBriefText(t, get(page, 200), nil, []string{"Release review", "Awaiting input: roadmap"})
		generate(grant, briefTestDate, 303)
		view := get(page, 200)
		if upgraded {
			assertBriefText(t, view, []string{"Awaiting input: roadmap"}, nil)
		} else {
			assertBriefText(t, view, []string{"Release review"}, []string{"Awaiting input: roadmap"})
		}
	})

	peer.mailRevoked.Store(true)
	assertBriefText(t, get(page, 200), []string{"The selected mailbox is unavailable.", "Release review"}, []string{"Who can attend?", "#all/aa1"})
	peer.mailRevoked.Store(false)
	assertBriefText(t, get(page, 200), []string{"The selected mailbox is unavailable.", "Release review"}, []string{"Who can attend?", "#all/aa1"})
	configure("brief-cal", "brief-mail")
	grant = current().DailyBrief.ID
	peer.revokeOnList.Store(true)
	beforeMeta := peer.mailMeta.Load()
	generate(grant, briefTestDate, 303)
	assertBriefText(t, get(page, 200), []string{"The selected mailbox is unavailable.", "Standup"}, []string{"Who can attend?", "#all/aa1"})
	if peer.mailMeta.Load() != beforeMeta {
		t.Fatal("read Gmail contents after authorization disappeared")
	}
	peer.mailRevoked.Store(false)
	generate(grant, briefTestDate, 303)
	assertBriefText(t, get(page, 200), []string{"Release review", "Who can attend?"}, []string{"The selected mailbox is unavailable."})

	generate(grant, "2026-11-02", 303)
	assertBriefText(t, get(briefTestPath+"?date=2026-11-02", 200), []string{"No timed meetings in this window.", "No questions or requests found in the mail subjects."}, []string{"source is unavailable", "Who can attend?"})
	generate(grant, "2026-11-03", 303)
	assertBriefText(t, get(briefTestPath+"?date=2026-11-03", 200), []string{"Calendar coverage is partial."}, []string{"No timed meetings in this window."})

	mailChecks := peer.mailChecks.Load()
	configure("brief-cal", "")
	grant = current().DailyBrief.ID
	generate(grant, briefTestDate, 303)
	assertBriefText(t, get(page, 200), []string{"No mailbox selected.", "Standup"}, []string{"Who can attend?"})
	if peer.mailChecks.Load() != mailChecks {
		t.Fatal("inspected an unselected mailbox")
	}
	calChecks := peer.calChecks.Load()
	configure("", "brief-mail")
	grant = current().DailyBrief.ID
	generate(grant, briefTestDate, 303)
	assertBriefText(t, get(page, 200), []string{"No calendar selected.", "Who can attend?"}, []string{"eid=release"})
	if peer.calChecks.Load() != calChecks {
		t.Fatal("inspected an unselected calendar")
	}
	if err = a.store.Transaction(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM run)+(SELECT count(*) FROM delivery_request)+(SELECT count(*) FROM automation_fire)`).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("personal brief unexpectedly created %d run, delivery, or fire rows", count)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if result, err := a.ManageMemory(ctx, "brief-forget", memory.Mutation{Operation: "forget", Category: "preferences"}); err != nil || result["accepted"] != true {
		t.Fatal("Forget failed", result, err)
	}
	assertBriefText(t, get(page, 200), []string{"Authorize your sources again"}, []string{"Who can attend?", "#all/aa3"})
	generate(grant, briefTestDate, 403)
	configure("brief-cal", "brief-mail")
	grant = current().DailyBrief.ID
	generate(grant, briefTestDate, 303)
	if err = host.Store.Stop(ctx, true); err != nil {
		t.Fatal(err)
	}
	assertBriefText(t, get(page, 200), []string{"The daily brief plugin is unavailable."}, []string{"Who can attend?", "#all/aa3"})
	generate(grant, briefTestDate, 503)
	post(url.Values{"action": {"stop"}, "revision": {fmt.Sprint(current().Revision)}}, 303)
	if current().DailyBrief != nil {
		t.Fatal("stop did not remove the persisted grant")
	}
	if err = host.Store.Stop(ctx, false); err != nil {
		t.Fatal(err)
	}
	before := peer.calReads.Load() + peer.mailLists.Load()
	generate(grant, briefTestDate, 409)
	assertBriefText(t, get(page, 200), nil, []string{"Who can attend?", "#all/aa3", `value="generate"`})
	if got := peer.calReads.Load() + peer.mailLists.Load(); got != before {
		t.Fatal("a stale request resumed stopped source access")
	}
	configure("brief-cal", "brief-mail")
	grant = current().DailyBrief.ID
	generate(grant, briefTestDate, 303)
	if _, err = host.Store.Deactivate(ctx, "brief-deactivate", initial.Revision); err != nil {
		t.Fatal(err)
	}
	assertBriefText(t, get(page, 200), []string{"The daily brief plugin is unavailable."}, []string{"Who can attend?", "#all/aa3"})
	generate(grant, briefTestDate, 503)
	post(url.Values{"action": {"stop"}, "revision": {fmt.Sprint(current().Revision)}}, 303)
}

func briefResponse(t *testing.T, res *http.Response, want int) string {
	t.Helper()
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("HTTP %d, want %d, cache %q, err %v: %.1000s", res.StatusCode, want, res.Header.Get("Cache-Control"), err, body)
	}
	return string(body)
}

func assertBriefText(t *testing.T, body string, present, absent []string) {
	t.Helper()
	for _, word := range present {
		if !strings.Contains(body, word) {
			t.Errorf("missing brief evidence %q", word)
		}
	}
	for _, word := range absent {
		if strings.Contains(body, word) {
			t.Errorf("unexpected brief evidence %q", word)
		}
	}
}

func verifyBriefUpgrade(t *testing.T, a *App, host rsi.Host, baseline string, check func(bool)) {
	t.Helper()
	ctx := context.Background()
	graph, err := host.Store.Graph(ctx, baseline)
	if err != nil {
		t.Fatal(err)
	}
	var owner, rawPolicy string
	if err = a.store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT p.policy_id,p.policy_json FROM rsi_candidate c JOIN rsi_policy p USING(policy_id) WHERE c.target=?", baseline).Scan(&owner, &rawPolicy)
	}); err != nil {
		t.Fatal(err)
	}
	assertDefaultOwnerInventory(t, graph.Graph.Bindings, rawPolicy)
	candidate, err := host.Install(ctx, briefCandidatePackage(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := range graph.Graph.Bindings {
		if graph.Graph.Bindings[i].InstanceID == "daily-brief" {
			graph.Graph.Bindings[i].PackageDigest = candidate.Digest
		}
	}
	target, err := host.Prepare(ctx, graph.Graph)
	if err != nil {
		t.Fatal(err)
	}
	activate := func(id, from, to string) {
		t.Helper()
		if err := host.Propose(ctx, rsi.Candidate{ID: id, Baseline: from, Target: to, PolicyID: owner, Goal: "Verify personal brief subject policy"}); err != nil {
			t.Fatal(err)
		}
		decision, err := host.Verify(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = host.Activate(ctx, rsi.Activation{OperationID: id, Expected: from, Target: to, DecisionID: decision}); err != nil {
			t.Fatal(err)
		}
	}
	activate("brief-test-upgrade", baseline, target.Revision)
	check(true)
	activate("brief-test-rollback", target.Revision, baseline)
	check(false)
}

func briefCandidatePackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src, err := filepath.Abs("../plugin/dailybrief/brief.go")
	if err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(code), `"decision needed",`, `"awaiting input", "decision needed",`, 1)
	if changed == string(code) {
		t.Fatal("candidate has no policy change")
	}
	changed = strings.Replace(changed, `Version: "1.0.0"`, `Version: "1.1.0"`, 1)
	overlay, patch := filepath.Join(t.TempDir(), "overlay.json"), filepath.Join(t.TempDir(), "brief.go")
	if err = os.WriteFile(patch, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(map[string]any{"Replace": map[string]string{src: patch}})
	if err = os.WriteFile(overlay, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-overlay", overlay, "-o", filepath.Join(dir, "plugin"), "../../cmd/plugins/daily-brief").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	raw, err := os.ReadFile("../../plugins/daily-brief/steward.plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest rsiplugin.Manifest
	if err = rsiplugin.Decode(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Version = "1.1.0"
	manifest, err = rsi.Seal(dir, manifest)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(manifest)
	if err = os.WriteFile(filepath.Join(dir, "steward.plugin.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
