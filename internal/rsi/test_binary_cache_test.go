package rsi_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/z-chenhao/assistant/tests/harness/testbinary"
)

var fixtureBinaries = testbinary.New("steward-rsi-test-bins-")

func buildFixturePlugin(t *testing.T, name, directory, overlay string) {
	t.Helper()
	pkg := "../../cmd/plugins/" + name
	target := filepath.Join(directory, "plugin")
	if overlay == "" {
		fixtureBinaries.Build(t, pkg, target)
		return
	}
	if out, err := exec.Command("go", "build", "-overlay", overlay, "-o", target, pkg).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
