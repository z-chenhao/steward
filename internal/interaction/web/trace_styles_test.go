package web

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/observability"
)

func TestTraceStylePermissionsMatchOriginal(t *testing.T) {
	// Independent fingerprint of the previous Host selector, property and
	// exact-value table. Styling edits require explicit review of permissions.
	const originalPermissions = "e3859308f7158acbb017a720059c27d864249355e3a88daa41faaf02e79ee7a2"
	hash := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(traceStyleValues)) {
		values := strings.Split(traceStyleValues[key], "|")
		slices.Sort(values)
		fmt.Fprintf(hash, "%s\x00%s\n", key, strings.Join(values, "|"))
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != originalPermissions {
		t.Fatalf("Trace stylesheet permissions changed: %s", got)
	}
	legacy := httptest.NewRecorder()
	languageServer().legacyTraceStylesheet(legacy, httptest.NewRequest("GET", "/trace/legacy-activity-v1.css", nil))
	const originalStyle = "d86f8747939bf155a2f4bee835bc1690705364aff46bd150aeb6c8cff76bd88d"
	if legacy.Code != 200 || fmt.Sprintf("%x", sha256.Sum256(legacy.Body.Bytes())) != originalStyle {
		t.Fatal("original Trace stylesheet response changed")
	}
}

func TestAppsAndMemoryStyleSlotsMatchOriginal(t *testing.T) {
	for _, original := range []struct {
		name, digest string
		slots        map[string]string
	}{
		{"Apps", "406f3522c6b8fbad257a8c37c9bd6cc8dfc7856c5dcf90cad0e9fe8c7605eaab", appStyleSlots},
		{"Memory", "edbbbad47b875fa5bae423084b465abc301a444d3a826cb90c7bb13523b75b5b", memoryStyleSlots},
	} {
		hash := sha256.New()
		for _, selector := range slices.Sorted(maps.Keys(original.slots)) {
			properties := strings.Fields(original.slots[selector])
			slices.Sort(properties)
			fmt.Fprintf(hash, "%s\x00%s\n", selector, strings.Join(properties, " "))
		}
		if got := fmt.Sprintf("%x", hash.Sum(nil)); got != original.digest {
			t.Fatalf("%s stylesheet permissions changed: %s", original.name, got)
		}
	}
}

func TestTraceStylesOriginalIndependentLayoutAndPassiveBoundary(t *testing.T) {
	raw, err := os.ReadFile("../../plugin/traceinspector/view/trace-activity.css")
	if err != nil {
		t.Fatal(err)
	}
	if err = validateTraceStylesheet(string(raw)); err != nil {
		t.Fatal(err)
	}
	changed := strings.ReplaceAll(string(raw), "height:88px", "height:96px")
	changed = strings.ReplaceAll(changed, "--timeline-width:44%", "--timeline-width:48%")
	changed = strings.ReplaceAll(changed, ".obs-tree-guides>span{width:12px", ".obs-tree-guides>span{width:16px")
	changed = strings.ReplaceAll(changed, ".obs-wire-reader{display:grid;gap:20px}", ".obs-wire-reader{display:grid;gap:24px}")
	if changed == string(raw) {
		t.Fatal("unchanged")
	}
	if err = validateTraceStylesheet(changed); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`.obs-activity{background:url(/private)}`, `@import url(/private);`, `.obs-activity[data-trace-id=private]{padding:8px}`, `body{display:none}`, `.obs-tree-guides>span:last-child::after{content:"private"}`, `.obs-tree-guides>span:last-child::after{content:attr(data-private)}`, `.obs-node-name{display:none!important}`, `.observation-node[data-running=private] .obs-bar{fill:var(--foreground)}`, `.obs-tree-pane{--timeline-width:url(/private)}`, `.obs-node-name{display:none}`, `@container private (max-width:340px){.obs-generation-metrics{gap:12px 8px}}`, `.obs-activity-heading{font-size:0}`, `.obs-activity-chart{height:0}`, `.obs-activity-footer>output{display:none}`, `.obs-activity{padding:8px!important}`, `.obs-activity{content:attr(data-private)}`} {
		if validateTraceStylesheet(bad) == nil {
			t.Fatalf("unsafe style accepted: %s", bad)
		}
	}
}
func TestTraceStylesRoutePinsFrozenResourceAndRejectsUnknownStyle(t *testing.T) {
	ref := "sha256:" + strings.Repeat("a", 64)
	reader := &traceProgramOnlyReader{program: observability.TraceProgram{ReaderRevision: ref, Stylesheet: ".obs-activity-chart{height:96px}"}}
	s := languageServer()
	s.Traces = reader
	for _, q := range []string{"", "reader_revision=", "reader_revision=bad", "reader_revision=" + ref + "&reader_revision=" + ref, "reader_revision=" + ref + "&other=1"} {
		w := httptest.NewRecorder()
		s.traceStylesheet(w, httptest.NewRequest("GET", "http://127.0.0.1/api/developer/traces/style?"+q, nil))
		if w.Code != 400 {
			t.Fatal(w.Code, q)
		}
	}
	w := httptest.NewRecorder()
	s.traceStylesheet(w, httptest.NewRequest("GET", "http://127.0.0.1/api/developer/traces/style?reader_revision="+ref, nil))
	if w.Code != 200 || w.Body.String() != reader.program.Stylesheet || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	reader.program.Stylesheet = `body{display:none}`
	w = httptest.NewRecorder()
	s.traceStylesheet(w, httptest.NewRequest("GET", "http://127.0.0.1/api/developer/traces/style?reader_revision="+ref, nil))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}
