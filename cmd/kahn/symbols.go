package main

import (
	"cmp"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"kahn/internal/model"
	"kahn/internal/parser"
)

type symbol struct {
	Name    string   `json:"name"`
	Plural  string   `json:"plural"`
	Members []member `json:"members"`
	// Broken means a sentence was skipped, so members may be missing.
	Broken bool `json:"broken"`
}

type member struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // "field" or "link"
}

// symbols lists what the entity files define, for editors.
// Files are often half typed, so errors are skipped rather than reported.
func symbols(root string, out io.Writer) error {
	list := []symbol{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".entity.kh") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		file, problem := parser.Parse(path, string(src))
		if file == nil {
			return nil
		}
		s := symbol{Name: file.Entity, Plural: cmp.Or(file.Plural, model.Plural(file.Entity)),
			Members: []member{}, Broken: problem != nil}
		for _, f := range file.Fields {
			s.Members = append(s.Members, member{f.Name, "field"})
		}
		for _, r := range file.Relations {
			if !r.Many {
				s.Members = append(s.Members, member{cmp.Or(r.Name, r.Target), "link"})
			}
		}
		list = append(list, s)
		return nil
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(list)
}
