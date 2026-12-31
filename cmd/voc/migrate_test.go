package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vof/internal/generate"
	"vof/internal/model"
	"vof/internal/parser"
)

func entity(t *testing.T, text string) *model.Model {
	t.Helper()
	f, err := parser.Parse("thing.entity.vf", text)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.Build([]*parser.File{f})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBuildThenMigrate(t *testing.T) {
	out := t.TempDir()
	read := func(path string) string {
		data, _ := os.ReadFile(filepath.Join(out, path))
		return string(data)
	}
	old := entity(t, "one entity.thing has name")
	new := entity(t, "one entity.thing has name\none entity.thing may have note")

	if err := migrate(out, old, "app", io.Discard); err == nil {
		t.Error("migrate ran before there was a migration")
	}
	if _, err := build(out, old, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	first := read(generate.MigrationFile)
	if first == "" || read(generate.SnapshotFile) == "" {
		t.Fatal("build wrote no migration or snapshot")
	}
	snapshot := read(generate.SnapshotFile)
	if _, err := build(out, new, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	if read(generate.MigrationFile) != first || read(generate.SnapshotFile) != snapshot {
		t.Error("build changed the history")
	}
	if err := migrate(out, new, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	if read("db/migrations/00002_changes.sql") == "" || read(generate.SnapshotFile) == snapshot {
		t.Error("migrate wrote nothing")
	}
	if err := migrate(out, old, "app", io.Discard); err == nil {
		t.Error("dropping a column was written")
	}
	if read("db/migrations/00003_changes.sql") != "" {
		t.Error("a risky change wrote a file")
	}
	// The draft deletes nothing until you say so.
	if got := read(generate.ChangesFile); !strings.Contains(got, "\n# remove entity.thing.note\n") {
		t.Errorf("draft is %q", got)
	}
	if err := migrate(out, old, "app", io.Discard); err == nil {
		t.Error("an untouched draft removed a column")
	}
	os.WriteFile(filepath.Join(out, generate.ChangesFile), []byte("remove entity.thing.note\n"), 0o644)
	if err := migrate(out, old, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read("db/migrations/00003_changes.sql"), "DROP COLUMN note") || read(generate.ChangesFile) != "" {
		t.Error("the answer was not used up")
	}
}
