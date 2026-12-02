package testdeps_test

import (
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/tests/harness/testdeps"
)

func TestSQLiteAdapterDependencyBoundaries(t *testing.T) {
	const module = "github.com/z-chenhao/assistant/"
	adapters := []string{"internal/computer/sqlite", "internal/operations/sqlite"}
	graph := testdeps.List(t, "../../../"+adapters[0], "../../../"+adapters[1])
	for _, path := range adapters {
		t.Run(path, func(t *testing.T) {
			pkg, ok := graph[module+path]
			if !ok {
				t.Fatalf("compiler graph is missing %s", path)
			}
			for _, dependency := range pkg.Deps {
				for _, forbidden := range []string{"internal/app", "internal/agent/sqlite", "internal/llm/bridge", "internal/llm/provider"} {
					root := module + forbidden
					if dependency == root || strings.HasPrefix(dependency, root+"/") {
						t.Errorf("%s depends on %s; obtain domain values or the transaction seam from the owning runtime", path, dependency)
					}
				}
			}
		})
	}
}
