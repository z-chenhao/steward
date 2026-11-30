package sqlite

import (
	"embed"
	"fmt"
	"strings"
)

const currentSchemaVersion = 90

//go:embed migrations/*.sql
var migrationSources embed.FS

var migrations = loadMigrationCatalog()

// The numeric filename is the migration version and determines replay order.
func loadMigrationCatalog() []string {
	files, err := migrationSources.ReadDir("migrations")
	if err != nil {
		panic(fmt.Errorf("read embedded migration catalog: %w", err))
	}
	if len(files) != currentSchemaVersion {
		panic(fmt.Sprintf("migration catalog contains %d files for schema version %d", len(files), currentSchemaVersion))
	}
	scripts := make([]string, len(files))
	for i, file := range files {
		name := file.Name()
		if file.IsDir() || !strings.HasPrefix(name, fmt.Sprintf("%03d_", i+1)) {
			panic(fmt.Sprintf("expected migration %03d, found %s", i+1, name))
		}
		raw, err := migrationSources.ReadFile("migrations/" + name)
		if err != nil {
			panic(fmt.Errorf("read embedded migration %s: %w", name, err))
		}
		scripts[i] = string(raw)
	}
	return scripts
}

func migrationAt(version int) string { return migrations[version-1] }
