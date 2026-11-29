package app

import (
	"context"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/config"
	"github.com/z-chenhao/assistant/internal/connectedapps"
	"github.com/z-chenhao/assistant/internal/interaction/web"
	"github.com/z-chenhao/assistant/internal/llm/memory"
	"github.com/z-chenhao/assistant/internal/rsi"
)

type appsPresentationFixture struct {
	t               *testing.T
	cfg             config.Config
	secrets         *memory.SecretStore
	carrier         string
	tokenRef, token string
	app             *App
	host            rsi.Host
	server          *web.Server
	reads           int
}

func newAppsPresentationFixture(t *testing.T, ctx context.Context, name string) *appsPresentationFixture {
	t.Helper()
	root := t.TempDir()
	cfg, err := config.Load("", func(k string) (string, bool) { return root, k == "STEWARD_DATA_ROOT" })
	if err != nil {
		t.Fatal(err)
	}
	f := &appsPresentationFixture{
		t: t, cfg: cfg, secrets: memory.New(), carrier: filepath.Join(t.TempDir(), "steward"),
		tokenRef: "credential:" + name + "-owner", token: "synthetic-" + name + "-owner-atleast24",
	}
	if err := f.secrets.Put(ctx, f.tokenRef, []byte(f.token)); err != nil {
		t.Fatal(err)
	}
	f.open(ctx)
	t.Cleanup(func() { _ = f.app.Close() })
	if _, err := f.app.BindChannel(ctx, "web", "browser", "local", true, 0); err != nil {
		t.Fatal(err)
	}
	buildTestBinary(t, "../../cmd/steward", f.carrier)
	f.bind()
	f.seed(ctx)
	return f
}

func (f *appsPresentationFixture) open(ctx context.Context) {
	f.t.Helper()
	a, err := OpenRuntimeWithSecrets(ctx, f.cfg, f.secrets)
	if err != nil {
		f.t.Fatal(err)
	}
	f.app = a
	f.app.eventsRequired.Store(false)
}

func (f *appsPresentationFixture) reopen(ctx context.Context) {
	f.t.Helper()
	if err := f.app.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open(ctx)
	f.bind()
}

func (f *appsPresentationFixture) bind() {
	f.host = f.app.Plugins()
	f.host.Catalog.Launcher = f.carrier
	f.app.connectedApps.Changed = nil
	f.server = &web.Server{Config: web.Config{TokenRef: f.tokenRef}, Core: f.app, Secrets: f.secrets, Apps: f.app.connectedApps, Interface: func(ctx context.Context, ref, locale string) (web.AppInterfacePolicy, error) {
		f.reads++
		return f.app.appsInterfaceWithHost(ctx, f.host, ref, locale)
	}}
}

func (f *appsPresentationFixture) seed(ctx context.Context) {
	f.t.Helper()
	state, err := f.app.store.LoadApps(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	state.UserID = "owner"
	state.Connections = []connectedapps.Connection{
		{ID: "keeper", Toolkit: "gmail", Name: "Gmail", Alias: "work", AccountID: "ca_keeper", Status: "active"},
		{ID: "closing", Toolkit: "gmail", Name: "Gmail", Alias: "public", Public: true, Status: "active"},
	}
	if err := f.app.store.SaveApps(ctx, state, state.Revision); err != nil {
		f.t.Fatal(err)
	}
}

func (f *appsPresentationFixture) get(path, ref string) *httptest.ResponseRecorder {
	if ref != "" {
		path += "?interface_revision=" + url.QueryEscape(ref)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+path, nil)
	r.Header.Set("Authorization", "Bearer "+f.token)
	w := httptest.NewRecorder()
	f.server.ServeHTTP(w, r)
	return w
}

func (f *appsPresentationFixture) post(ref string, jsonReply bool) *httptest.ResponseRecorder {
	form := url.Values{"action": {"disconnect"}, "connection": {"closing"}, "interface_revision": {ref}}
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/apps/configure", strings.NewReader(form.Encode()))
	r.Header.Set("Authorization", "Bearer "+f.token)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if jsonReply {
		r.Header.Set("Accept", "application/json")
	}
	w := httptest.NewRecorder()
	f.server.ServeHTTP(w, r)
	return w
}
