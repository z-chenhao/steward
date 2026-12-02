package webaccess

import (
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/tests/harness/testdeps"
)

// Inspect transitive compiler dependencies: an adapter hidden behind another
// package must not pull research policy or platform state back into a connector.
func TestWebAccessDependencyBoundaries(t *testing.T) {
	for _, pkg := range testdeps.List(t, ".", "../../connector/...", "../../webcontent") {
		root := pkg.ImportPath[:strings.Index(pkg.ImportPath, "/internal/")+len("/internal/")]
		for _, dep := range pkg.Deps {
			platform := dep == "database/sql" || dep == root+"agent" || strings.HasPrefix(dep, root+"agent/") || dep == root+"app" || strings.HasPrefix(dep, root+"app/") || dep == root+"llm/bridge"
			policy := strings.HasPrefix(dep, root+"plugin/") || dep == root+"tool" || strings.HasPrefix(dep, root+"tool/")
			if platform || pkg.ImportPath != root+"plugin/webaccess" && policy {
				t.Errorf("%s depends on policy/platform %s", pkg.ImportPath, dep)
			}
			if pkg.ImportPath == root+"webcontent" && (strings.HasPrefix(dep, root+"connector/") || dep == root+"llm" || strings.HasPrefix(dep, root+"llm/")) {
				t.Errorf("content processing depends on a service adapter: %s", dep)
			}
		}
	}
}
