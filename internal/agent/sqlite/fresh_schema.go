package sqlite

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
)

// This folds the schema and startup seed rows of the first ninety-one migrations.
// Later migrations apply normally, including on new databases.
const freshSchemaVersion = 91

//go:embed schema.sql
var freshSchemaSQL string

func freshSchemaHeader(scripts []string) string {
	hash := sha256.New()
	for _, script := range scripts {
		fmt.Fprintf(hash, "%d\n", len(script))
		hash.Write([]byte(script))
	}
	return fmt.Sprintf("-- Generated empty schema v%d; migrations SHA-256: %x\n"+
		"-- Update: go test ./internal/agent/sqlite -run '^TestFreshSchemaSnapshotMatchesHistory$' -args -update-state-schema\n", freshSchemaVersion, hash.Sum(nil))
}
