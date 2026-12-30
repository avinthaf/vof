package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vof/internal/generate"
	"vof/internal/model"
)

// history is what a project already has: migrations and their snapshot.
type history struct {
	migrations []string
	snapshot   *generate.Schema // nil when there is none to trust
}

func readHistory(out string) (history, error) {
	var h history
	var err error
	h.migrations, err = filepath.Glob(filepath.Join(out, "db", "migrations", "*.sql"))
	// With no migrations, an old snapshot describes nothing.
	if err != nil || len(h.migrations) == 0 {
		return h, err
	}
	data, err := os.ReadFile(filepath.Join(out, generate.SnapshotFile))
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	h.snapshot, err = generate.ReadSnapshot(data)
	return h, err
}

func saveSnapshot(out string, s *generate.Schema, log io.Writer) error {
	path := filepath.Join(out, generate.SnapshotFile)
	data := generate.Snapshot(s)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	fmt.Fprintln(log, "wrote", path)
	return os.WriteFile(path, data, 0o644)
}

// build writes the app. It only ever writes the first migration.
func build(out string, m *model.Model, module string, log io.Writer) (map[string][]byte, error) {
	files, err := generate.Files(m, module)
	if err != nil {
		return nil, err
	}
	h, err := readHistory(out)
	if err != nil {
		return nil, err
	}
	schema := generate.SchemaOf(m)
	if h.snapshot != nil {
		// Migrations are never rewritten.
		output := files[generate.MigrationFile]
		delete(files, generate.MigrationFile)
		if err := write(out, files); err != nil {
			return nil, err
		}
		files[generate.MigrationFile] = output
		if sql, risks := generate.Migration(h.snapshot, schema); sql != "" || len(risks) > 0 {
			fmt.Fprintln(log, "\nwarning: the database is behind your .vf files. Run: voc migrate")
		}
		return files, nil
	}
	// Either there is no migration, or the first one still matches.
	if err := write(out, files); err != nil {
		return nil, err
	}
	return files, saveSnapshot(out, schema, log)
}

// migrate writes the next migration. A risky change writes nothing.
func migrate(out string, m *model.Model, module string, log io.Writer) error {
	h, err := readHistory(out)
	if err != nil {
		return err
	}
	if len(h.migrations) == 0 {
		return errors.New("there is no first migration yet. Run: voc build")
	}
	schema := generate.SchemaOf(m)
	if h.snapshot == nil {
		files, err := generate.Files(m, module)
		if err != nil {
			return err
		}
		old, err := os.ReadFile(filepath.Join(out, generate.MigrationFile))
		if err != nil || len(h.migrations) > 1 || !bytes.Equal(old, files[generate.MigrationFile]) {
			return fmt.Errorf("there is no %s, so voc cannot tell what the database looks like.\n"+
				"Build once from the .vf files that made your migrations", generate.SnapshotFile)
		}
		fmt.Fprintln(log, "nothing to migrate")
		return saveSnapshot(out, schema, log)
	}
	sql, risks := generate.Migration(h.snapshot, schema)
	if len(risks) > 0 {
		var list []string
		for _, r := range risks {
			list = append(list, r.String())
		}
		return fmt.Errorf("nothing was written. These changes are risky:\n\n%s", strings.Join(list, "\n\n"))
	}
	if sql == "" {
		fmt.Fprintln(log, "nothing to migrate")
		return nil
	}
	last := 0
	for _, path := range h.migrations {
		number, _, _ := strings.Cut(filepath.Base(path), "_")
		n, err := strconv.Atoi(number)
		if err != nil {
			return fmt.Errorf("%s: a migration's name starts with its number", path)
		}
		last = max(last, n)
	}
	path := filepath.Join(out, "db", "migrations", fmt.Sprintf("%05d_changes.sql", last+1))
	if err := os.WriteFile(path, []byte(sql), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(log, "wrote", path)
	return saveSnapshot(out, schema, log)
}
