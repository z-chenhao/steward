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

func TestPluginReclaimRetainsReferencedAndUnabandonedGraphsAndVersionIdentity(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	active := install(t, f, manifest())
	g := graph(t, f, active, "-old")
	activate(t, f, g, "old-reclaim")
	abandon := rsi.GraphAbandonment{OperationID: "abandon-live", Revision: g.Revision}
	if err := f.host.Store.AbandonGraph(ctx, abandon); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("abandonment of active graph: %v", err)
	}
	run, err := f.actor.Submit(ctx, "retained", "use original")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Store.Deactivate(ctx, "disable-reclaim", g.Revision); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.AbandonGraph(ctx, abandon); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("abandonment of historical Run graph: %v", err)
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
	pending := graph(t, f, prepared, "-pending")
	quarantined := graph(t, f, prepared, "-quarantined")
	unusedGraph := graph(t, f, prepared, "-prepared")
	policy := rsi.Policy{ID: "pending-policy", Cases: []rsi.Case{{InstanceID: "test", Contract: "steward.echo/1", Input: []byte(`{"text":"owner"}`), Expected: []byte(`{"text":"owner-pending"}`)}}}
	if err := f.host.Store.PutPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Propose(ctx, rsi.Candidate{ID: "pending-candidate", Target: pending.Revision, PolicyID: policy.ID, Goal: "owner candidate"}); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.Quarantine(ctx, quarantined.Revision); err != nil {
		t.Fatal(err)
	}
	for _, pin := range []rsi.ResolvedGraph{pending, quarantined} {
		if err := f.host.Store.AbandonGraph(ctx, rsi.GraphAbandonment{OperationID: "abandon-pinned", Revision: pin.Revision}); !errors.Is(err, rsi.ErrConflict) {
			t.Fatalf("abandonment of a pinned preparation: %v", err)
		}
	}
	if err := f.host.Store.Retire(ctx, prepared.Digest); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Reclaim(ctx, prepared.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("reclaim of a prepared graph: %v", err)
	}
	abandon = rsi.GraphAbandonment{OperationID: "abandon-unused", Revision: unusedGraph.Revision}
	if err := f.host.Store.AbandonGraph(ctx, abandon); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.AbandonGraph(ctx, rsi.GraphAbandonment{OperationID: abandon.OperationID, Revision: pending.Revision}); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("operation identity accepted with a different revision: %v", err)
	}
	if err := f.host.Reclaim(ctx, prepared.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("abandonment reclaimed bytes shared with a retained graph: %v", err)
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
	interruptedGraph := graph(t, f, interrupted, "-abandoned")
	for _, p := range []rsi.Package{unused, interrupted} {
		if err := f.host.Store.Retire(ctx, p.Digest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`DELETE FROM rsi_graph WHERE revision=?`, interruptedGraph.Revision); err == nil {
		t.Fatal("unreferenced graph was deleted without an explicit owner operation")
	}
	if _, err := f.db.Exec(`CREATE TRIGGER fail_abandon_audit BEFORE INSERT ON rsi_audit WHEN new.kind='graph.abandoned' BEGIN SELECT RAISE(ABORT,'injected audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	abandon := rsi.GraphAbandonment{OperationID: "abandon-interrupted", Revision: interruptedGraph.Revision}
	if err := f.host.Store.AbandonGraph(ctx, abandon); err == nil {
		t.Fatal("abandonment succeeded without audit")
	}
	if _, err := f.host.Store.Graph(ctx, interruptedGraph.Revision); err != nil {
		t.Fatal("failed audit did not retain graph", err)
	}
	if err := f.host.Reclaim(ctx, interrupted.Digest); !errors.Is(err, rsi.ErrConflict) {
		t.Fatal("failed audit did not retain package", err)
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_abandon_audit`); err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.AbandonGraph(ctx, abandon); err != nil {
		t.Fatal(err)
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
	if _, err := cold.Plugins().Graph(ctx, interruptedGraph.Revision); !errors.Is(err, rsi.ErrNotFound) {
		t.Fatal("abandoned preparation recovered after reopening", err)
	}
	if _, err := f.host.Catalog.Load(base.Digest); err != nil {
		t.Fatalf("prepared package was lost: %v", err)
	}
	audit, err := cold.Plugins().Audit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authorized, finished, abandoned := 0, 0, 0
	for _, record := range audit {
		if record.Reference == interruptedGraph.Revision && record.Kind == "graph.abandoned" {
			abandoned++
		}
		if record.Reference == interrupted.Digest || record.Reference == unused.Digest {
			switch record.Kind {
			case "package.reclaim-authorized":
				authorized++
			case "package.reclaimed":
				finished++
			}
		}
	}
	if authorized != 2 || finished != 2 || abandoned != 1 {
		t.Fatalf("wrong recovery audit: authorized %d, completed %d, abandoned %d", authorized, finished, abandoned)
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
