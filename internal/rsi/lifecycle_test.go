package rsi_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	agentsqlite "github.com/z-chenhao/assistant/internal/agent/sqlite"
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

func TestPluginWorkerReclaimsRetiredPackagesAfterInterruptedRename(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	base := install(t, f, manifest())
	retained := graph(t, f, base, "-retain")
	if err := f.host.Store.Retire(ctx, base.Digest); err != nil {
		t.Fatal(err)
	}
	m := manifest()
	m.Version = "1.0.1"
	unused := install(t, f, m)
	m.Version = "1.0.2"
	interrupted := install(t, f, m)
	for _, p := range []rsi.Package{unused, interrupted} {
		if err := f.host.Store.Retire(ctx, p.Digest); err != nil {
			t.Fatal(err)
		}
	}
	if pending, err := f.host.Store.AuthorizeReclaim(ctx, interrupted.Digest); err != nil || !pending {
		t.Fatalf("authorize interrupted reclamation: %t, %v", pending, err)
	}
	path := f.host.Catalog.Path(interrupted.Digest)
	trash := filepath.Join(f.host.Catalog.Root, ".reclaim-"+filepath.Base(path))
	if err := os.Rename(path, trash); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cold, err := agentsqlite.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.Close()
	for i := 0; i < 2; i++ {
		if _, err := cold.Plugins().Work(ctx, f.host.Catalog); err != nil {
			t.Fatal(err)
		}
	}
	for _, removed := range []string{path, trash, f.host.Catalog.Path(unused.Digest)} {
		if _, err := os.Stat(removed); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retired bytes remain at %s: %v", filepath.Base(removed), err)
		}
	}
	if g, err := cold.Plugins().Graph(ctx, retained.Revision); err != nil || g.Graph.Bindings[0].PackageDigest != base.Digest {
		t.Fatalf("prepared graph was lost: %v", err)
	}
	if _, err := f.host.Catalog.Load(base.Digest); err != nil {
		t.Fatalf("prepared package was lost: %v", err)
	}
	audit, err := cold.Plugins().Audit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authorized, finished := 0, 0
	for _, record := range audit {
		if record.Reference == interrupted.Digest || record.Reference == unused.Digest {
			switch record.Kind {
			case "package.reclaim-authorized":
				authorized++
			case "package.reclaimed":
				finished++
			}
		}
	}
	if authorized != 2 || finished != 2 {
		t.Fatalf("repeated tick duplicated effect: authorized %d, completed %d", authorized, finished)
	}
}

func TestPluginReinstallFinishesInterruptedReclaimBeforeFirstWorkerTick(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	m := manifest()
	original := install(t, f, m)
	if err := f.host.Store.Retire(ctx, original.Digest); err != nil {
		t.Fatal(err)
	}
	if pending, err := f.host.Store.AuthorizeReclaim(ctx, original.Digest); err != nil || !pending {
		t.Fatalf("authorize interrupted reclamation: %t, %v", pending, err)
	}
	path := f.host.Catalog.Path(original.Digest)
	trash := filepath.Join(f.host.Catalog.Root, ".reclaim-"+filepath.Base(path))
	if err := os.Rename(path, trash); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cold, err := agentsqlite.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.Close()
	f.host.Store = cold.Plugins()
	reinstalled := install(t, f, m)
	if reinstalled.Digest != original.Digest {
		t.Fatalf("reinstall changed the original digest: %s", reinstalled.Digest)
	}
	if _, err := cold.Plugins().Work(ctx, f.host.Catalog); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(trash); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reclaim trash survives reinstall and first worker tick: %v", err)
	}
	graph(t, f, reinstalled, "-reinstalled")

	install(t, f, m)
	if _, err := cold.Plugins().Work(ctx, f.host.Catalog); err != nil {
		t.Fatal(err)
	}
	history, err := f.host.Store.Audit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, record := range history {
		if record.Reference == original.Digest {
			actions = append(actions, record.Kind)
		}
	}
	want := []string{"package.reinstalled", "package.reclaim-reconciled", "package.reclaim-authorized", "package.retired", "package.installed"}
	if !slices.Equal(actions, want) {
		t.Fatalf("package audit after reinstall and retry: %v", actions)
	}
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
