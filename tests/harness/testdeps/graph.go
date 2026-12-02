// Package testdeps reads the compiler's dependency graph for architecture tests.
package testdeps

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"testing"
	"time"
)

type Package struct {
	ImportPath string
	Imports    []string
	Deps       []string
}

// List indexes the packages emitted by go list. It accepts package patterns and
// go list flags such as -deps and -overlay for checks that inspect those graphs.
func List(t testing.TB, args ...string) map[string]Package {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"list", "-json"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %v\n%s", cmd.Args, err, &stderr)
	}
	graph := make(map[string]Package)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for {
		var pkg Package
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode dependencies from %v: %v", cmd.Args, err)
		}
		if _, duplicate := graph[pkg.ImportPath]; pkg.ImportPath == "" || duplicate {
			t.Fatalf("%v reported an empty or duplicate import path %q", cmd.Args, pkg.ImportPath)
		}
		graph[pkg.ImportPath] = pkg
	}
	if len(graph) == 0 {
		t.Fatalf("%v reported no packages", cmd.Args)
	}
	return graph
}
