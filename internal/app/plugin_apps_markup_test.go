package app

import (
	"context"
	"encoding/json"
	"github.com/z-chenhao/assistant/internal/config"
	"github.com/z-chenhao/assistant/internal/interaction/web"
	"github.com/z-chenhao/assistant/internal/llm/memory"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppsMarkupActualResourceVersionsRefsColdFrozenEffectsAndReceipts(t *testing.T) {
	ctx := context.Background()
	fixture := newAppsPresentationFixture(t, ctx, "markup")
	orderHTML := func(body string, variant bool) {
		t.Helper()
		if !strings.Contains(body, `class="section-navigation apps-connections"`) {
			t.Fatal("original sidebar absent", body)
		}
		if strings.Contains(body, `data-plugin-sidebar="v1.6"`) != variant {
			t.Fatal("actual markup resource not consumed", variant, body)
		}
		if !strings.Contains(body, `href="/settings/apps?app=gmail" data-app-open="gmail"`) {
			t.Fatal("original target binding changed", body)
		}
	}
	order := func(ref string, variant bool) {
		t.Helper()
		before := fixture.reads
		w := fixture.get("/settings/apps", ref)
		if w.Code != 200 || fixture.reads != before+1 {
			t.Fatal("sidebar unavailable/reselected", w.Code, fixture.reads, before, w.Body.String())
		}
		if strings.Contains(w.Body.String(), `data-plugin-copy="v1.6"`) != variant {
			t.Fatal("card markup resource not consumed", variant, w.Body.String())
		}
		orderHTML(w.Body.String(), variant)
	}
	order("", false)
	old, oldPolicy := prepareInterface(t, ctx, fixture.host, "0.5.0")
	activateInterface(t, ctx, fixture.host, "", old, oldPolicy, "markup-original-three-services")
	order("", false)
	_, profile, composition, card, sidebar, markup, err := fixture.app.store.AppsInterfaceSelection(ctx)
	if err != nil || !profile || !composition || !card || !sidebar || markup != 0 {
		t.Fatal("pre-sidebar fixture boundary", profile, composition, card, sidebar, err)
	}
	captured, err := fixture.app.appsInterfaceWithHost(ctx, fixture.host, "", "en")
	if err != nil {
		t.Fatal(err)
	}
	first, firstPolicy := prepareInterface(t, ctx, fixture.host, "1.0.0")
	activateInterface(t, ctx, fixture.host, old, first, firstPolicy, "markup-first")
	order("", false)
	second, secondPolicy := prepareInterface(t, ctx, fixture.host, "1.6.0")
	activateInterface(t, ctx, fixture.host, first, second, secondPolicy, "markup-actual-resource-variant")
	order("", true)
	order(first, false)
	order(old, false)
	reader := fixture.server.Interface
	fixture.server.Interface = func(context.Context, string, string) (web.AppInterfacePolicy, error) {
		fixture.reads++
		return captured, nil
	}
	order("", false)
	fixture.server.Interface = reader
	for i, jsonReply := range []bool{true, false} {
		if i > 0 {
			activateInterface(t, ctx, fixture.host, first, second, secondPolicy, "markup-before-native-effect")
		}
		fixture.seed(ctx)
		spy := &accountCloseStore{Store: fixture.app.store, afterSave: func(n int) {
			if n == 1 {
				activateInterface(t, ctx, fixture.host, second, first, firstPolicy, "markup-mid-effect-"+map[bool]string{true: "json", false: "native"}[jsonReply])
			}
		}}
		fixture.app.connectedApps.Store = spy
		before := fixture.reads
		w := fixture.post(second, jsonReply)
		after, err := fixture.app.store.LoadApps(ctx)
		if w.Code != 200 || fixture.reads != before+1 || spy.saves != 2 || err != nil || after.Connections[1].Status != "disconnected" || !after.Connections[1].RevocationConfirmed {
			t.Fatal("accepted original close lost/reselected/repeated", w.Code, fixture.reads, before, spy.saves, after, err, w.Body.String())
		}
		body := w.Body.String()
		if jsonReply {
			var reply map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			if reply["presentation_unavailable"] != "" || !strings.Contains(reply["accounts_html"], second) {
				t.Fatal("accepted account fragment lost original profile", reply)
			}
			body = reply["sidebar_html"]
		}
		orderHTML(body, true)
		fixture.app.connectedApps.Store = fixture.app.store
		order("", false)
	}
	activateInterface(t, ctx, fixture.host, first, second, secondPolicy, "markup-cold-baseline")
	fixture.reopen(ctx)
	order("", true)
	order(old, false)
	activateInterface(t, ctx, fixture.host, second, first, firstPolicy, "markup-rollback")
	order("", false)
	current := first
	for _, version := range []string{"3.2.0", "3.3.0", "3.5.0"} {
		bad, policy := prepareInterface(t, ctx, fixture.host, version)
		activateInterface(t, ctx, fixture.host, current, bad, policy, "markup-invalid-"+version)
		current = bad
		fixture.seed(ctx)
		if w := fixture.get("/settings/apps", ""); w.Code != 503 {
			t.Fatal("bad sidebar silently restored native", version, w.Code)
		}
		if w := fixture.get("/api/apps/detail?app=gmail", ""); w.Code != 200 {
			t.Fatal("sidebar vetoed nonconsumer account detail", version, w.Code, w.Body.String())
		}
		if w := fixture.get("/settings/apps/service", ""); w.Code != 200 {
			t.Fatal("sidebar vetoed nonconsumer service", version, w.Code)
		}
		for _, jsonReply := range []bool{true, false} {
			fixture.seed(ctx)
			spy := &accountCloseStore{Store: fixture.app.store}
			fixture.app.connectedApps.Store = spy
			before := fixture.reads
			w := fixture.post("", jsonReply)
			fixture.app.connectedApps.Store = fixture.app.store
			after, err := fixture.app.store.LoadApps(ctx)
			if w.Code != 200 || fixture.reads != before+1 || spy.saves != 2 || err != nil || after.Connections[1].Status != "disconnected" || !after.Connections[1].RevocationConfirmed {
				t.Fatal("optional sidebar hid/replayed accepted close", version, jsonReply, w.Code, fixture.reads, before, spy.saves, after, err)
			}
			if jsonReply {
				var reply map[string]string
				if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || reply["presentation_unavailable"] != "true" || reply["sidebar_html"] != "" || reply["accounts_html"] != "" {
					t.Fatal("invented partial native reply", reply, err)
				}
			} else if !strings.Contains(w.Body.String(), "The account action was accepted.") || strings.Contains(w.Body.String(), "data-apps ") {
				t.Fatal("native known receipt lost", w.Body.String())
			}
		}
		order(first, false)
		order(old, false)
	}
	activateInterface(t, ctx, fixture.host, current, old, oldPolicy, "markup-current-missing")
	if w := fixture.get("/settings/apps", ""); w.Code != 503 {
		t.Fatal("current pre-sidebar graph silently restored native", w.Code)
	}
	order(old, false)
	activateInterface(t, ctx, fixture.host, old, second, secondPolicy, "markup-before-quarantine")
	if err := fixture.host.Store.Quarantine(ctx, second); err != nil {
		t.Fatal(err)
	}
	if w := fixture.get("/settings/apps", second); w.Code != 503 {
		t.Fatal("retained sidebar bypassed quarantine", w.Code)
	}
	order(first, false)
	if _, err := fixture.host.Store.Deactivate(ctx, "markup-stop", second); err != nil {
		t.Fatal(err)
	}
	fixture.reopen(ctx)
	if w := fixture.get("/settings/apps", ""); w.Code != 503 {
		t.Fatal("cold stop restored native", w.Code)
	}
	order(first, false)
	order(old, false)
	_, profile, composition, card, sidebar, markup, err = fixture.app.store.AppsInterfaceSelection(ctx)
	if err != nil || !profile || !composition || !card || !sidebar || markup == 0 {
		t.Fatal("four durable boundaries lost", profile, composition, card, sidebar, err)
	}
}
func TestAppsMarkupOnlyNeverRestoresWholeNative(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cfg, err := config.Load("", func(k string) (string, bool) { return root, k == "STEWARD_DATA_ROOT" })
	if err != nil {
		t.Fatal(err)
	}
	secrets := memory.New()
	a, err := OpenRuntimeWithSecrets(ctx, cfg, secrets)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.eventsRequired.Store(false)
	if _, err := a.BindChannel(ctx, "web", "browser", "local", true, 0); err != nil {
		t.Fatal(err)
	}
	carrier := filepath.Join(t.TempDir(), "steward")
	buildTestBinary(t, "../../cmd/steward", carrier)
	host := a.Plugins()
	host.Catalog.Launcher = carrier
	revision, policy := prepareInterface(t, ctx, host, "3.4.0")
	activateInterface(t, ctx, host, "", revision, policy, "markup-only")
	_, p, c, v, b, markup, err := a.store.AppsInterfaceSelection(ctx)
	if err != nil || p || c || v || b || markup == 0 {
		t.Fatal("markup-only boundary", p, c, v, b, err)
	}
	if _, err := a.appsInterfaceWithHost(ctx, host, "", "en"); err == nil {
		t.Fatal("markup-only restored whole native")
	}
	const token = "synthetic-markup-only-atleast24"
	if err := secrets.Put(ctx, "credential:markup-only", []byte(token)); err != nil {
		t.Fatal(err)
	}
	server := &web.Server{Config: web.Config{TokenRef: "credential:markup-only"}, Core: a, Secrets: secrets, Apps: a.connectedApps, Interface: func(c context.Context, ref, locale string) (web.AppInterfacePolicy, error) {
		return a.appsInterfaceWithHost(c, host, ref, locale)
	}}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/settings/apps/service", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatal("markup-only HTTP restored native", w.Code)
	}
}
