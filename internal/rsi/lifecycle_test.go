package rsi_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
	"golang.org/x/sys/unix"
)

func TestPluginReclaimRetainsEveryPreparedGraphAndVersionIdentity(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	active := install(t, f, manifest())
	g := graph(t, f, active, "-old")
	activate(t, f, g, "old-reclaim")
	run, err := f.actor.Submit(ctx, "retained", "use original")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Store.Deactivate(ctx, "disable-reclaim", g.Revision); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.Retire(ctx, active.Digest); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Reclaim(ctx, active.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("reclaim of a frozen Run's package: %v", err)
	}
	result, err := f.host.Hook(ctx, rsiplugin.HookInput{Stage: rsiplugin.BeforeModelRequest, Execution: rsiplugin.Execution{RunID: run.RunID}})
	if err != nil || len(result.AdditionalContext) != 1 || result.AdditionalContext[0].Text != "note:-old" {
		t.Fatalf("frozen Run: %+v, %v", result, err)
	}

	m := manifest()
	m.Version = "1.0.1"
	prepared := install(t, f, m)
	graph(t, f, prepared, "-prepared")
	if err := f.host.Store.Retire(ctx, prepared.Digest); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Reclaim(ctx, prepared.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("reclaim of a prepared graph: %v", err)
	}

	m.Version = "1.0.2"
	unused := install(t, f, m)
	if err := f.host.Reclaim(ctx, unused.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("reclaim of an installed package: %v", err)
	}
	if err := f.host.Store.Retire(ctx, unused.Digest); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := f.host.Reclaim(ctx, unused.Digest); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(f.host.Catalog.Path(unused.Digest)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reclaimed bytes remain: %v", err)
		}
	}
	reinstalled := install(t, f, m)
	if reinstalled.Digest != unused.Digest {
		t.Fatalf("reinstall changed digest: %s", reinstalled.Digest)
	}
	graph(t, f, reinstalled, "-reinstalled")
}

func TestVerificationQuotaDoesNotHoldLiveDispatch(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	p := install(t, f, manifest())
	g := graph(t, f, p, "-live")
	activate(t, f, g, "live-quota")
	run, err := f.actor.Submit(ctx, "quota-run", "use the frozen service")
	if err != nil {
		t.Fatal(err)
	}
	// Hold the same kernel lease as another candidate-control process.
	lease, err := os.OpenFile(filepath.Join(f.host.Catalog.Root, ".candidate-session.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	queued, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := f.host.Prepare(queued, g.Graph); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("preparation bypassed the held quota: %v", err)
	}
	result, err := f.host.Hook(ctx, rsiplugin.HookInput{Stage: rsiplugin.BeforeModelRequest, Execution: rsiplugin.Execution{RunID: run.RunID}})
	if err != nil || len(result.AdditionalContext) != 1 || result.AdditionalContext[0].Text != "note:-live" {
		t.Fatalf("quota blocked live dispatch: %+v, %v", result, err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Prepare(ctx, g.Graph); err != nil {
		t.Fatalf("candidate quota did not recover: %v", err)
	}
}
