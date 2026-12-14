package migrations

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Backlog 57: de migraties zelf. Twee threads die tegelijk een migratie
// maken, kunnen hetzelfde nummer kiezen; goose weigert dat pas bij het
// starten van de server. Hier faalt het al in CI.

var name = regexp.MustCompile(`^(\d{5})_[a-z0-9_]+\.sql$`)

func TestMigrationFiles(t *testing.T) {
	files, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 100 {
		t.Fatalf("maar %d migraties", len(files))
	}
	seen := map[string]string{}
	for _, f := range files {
		m := name.FindStringSubmatch(f.Name())
		if m == nil {
			t.Errorf("%s: naam is niet 00000_iets.sql", f.Name())
			continue
		}
		if other, ok := seen[m[1]]; ok {
			t.Errorf("nummer %s dubbel: %s en %s", m[1], other, f.Name())
		}
		seen[m[1]] = f.Name()
		b, err := fs.ReadFile(FS, f.Name())
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		up, down := strings.Index(s, "-- +goose Up"), strings.Index(s, "-- +goose Down")
		switch {
		case up < 0:
			t.Errorf("%s: geen -- +goose Up", f.Name())
		case down < 0:
			t.Errorf("%s: geen -- +goose Down (elke migratie moet terug kunnen)", f.Name())
		case down < up:
			t.Errorf("%s: Down staat voor Up", f.Name())
		}
		if b, e := strings.Count(s, "-- +goose StatementBegin"), strings.Count(s, "-- +goose StatementEnd"); b != e {
			t.Errorf("%s: %d keer StatementBegin maar %d keer StatementEnd", f.Name(), b, e)
		}
	}
}
