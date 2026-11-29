// Package entrypoint owns the standard process boundary for bundled plugins.
package entrypoint

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// Run serves the plugin using the process streams and exits on protocol failure.
func Run(plugin rsiplugin.Plugin, diagnostics io.Writer) {
	if err := rsiplugin.Serve(context.Background(), os.Stdin, os.Stdout, plugin); err != nil {
		if diagnostics != nil {
			fmt.Fprintln(diagnostics, err)
		}
		os.Exit(1)
	}
}
