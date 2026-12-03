package llm_test

import (
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/tests/harness/testdeps"
)

// Check the compiler's dependency graph, including indirect dependencies, so
// moving an import behind another adapter cannot bypass the domain boundary.
func TestModelDependencyBoundaries(t *testing.T) {
	packages := testdeps.List(t, ".", "./provider", "./account", "./sqlite")
	root := ""
	for path := range packages {
		if strings.HasSuffix(path, "/internal/llm") {
			root = path
		}
	}
	if root == "" || len(packages) != 4 {
		t.Fatal("model packages were not inspected", packages)
	}
	for path, pkg := range packages {
		for _, dep := range pkg.Deps {
			switch path {
			case root:
				if strings.HasPrefix(dep, root+"/") {
					t.Errorf("model contracts depend on an adapter: %s", dep)
				}
			case root + "/provider":
				if strings.HasPrefix(dep, strings.TrimSuffix(root, "/llm")+"/") && !strings.HasPrefix(dep, root+"/provider/") {
					t.Errorf("wire protocols depend on Steward domain state: %s", dep)
				}
			case root + "/account", root + "/sqlite":
				if dep == root+"/bridge" || strings.HasPrefix(dep, root+"/bridge/") {
					t.Errorf("%s depends on RPC transport: %s", path, dep)
				}
			}
		}
	}
}
