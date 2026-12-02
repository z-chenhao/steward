package testdeps_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const sqlSchema = `(?:(?:\w+|"[^"]+"|\x60[^\x60]+\x60|\[[^\]]+\])\s*\.\s*)?`

var rsiLedgerMutation = regexp.MustCompile(`(?i)\b(?:(?:INSERT(?:\s+OR\s+\w+)?|REPLACE)\s+INTO|DELETE\s+FROM)\s+` +
	sqlSchema + `["\x60\[]?rsi_(?:call|state)\b|\bUPDATE(?:\s+OR\s+\w+)?\s+` +
	sqlSchema + `["\x60\[]?rsi_(?:call|state|event)\b`)

func TestRSILedgerUpdatesUseTheOwningStore(t *testing.T) {
	source := os.DirFS("../../../internal")
	files := token.NewFileSet()
	err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path == "rsi/sqlite" {
			return fs.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(files, path, raw, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if ok && literal.Kind == token.STRING {
				sql, err := strconv.Unquote(literal.Value)
				if err == nil && rsiLedgerMutation.MatchString(sql) {
					t.Errorf("internal/%s changes the RSI ledger; use internal/rsi/sqlite with the Host transaction", files.Position(literal.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
