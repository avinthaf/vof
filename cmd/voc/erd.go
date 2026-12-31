package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// The diagram is made of tables, as the database has them.
type diagram struct {
	Tables []diagramTable `json:"tables"`
	Links  []diagramLink  `json:"links"`
}

type diagramTable struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Junction bool            `json:"junction"` // made for a many-to-many link
	Columns  []diagramColumn `json:"columns"`
}

type diagramColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Optional bool   `json:"optional"`
	Key      string `json:"key"` // PK, FK or empty
}

// A link runs from the table holding the key to the one it points at.
type diagramLink struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Label    string `json:"label"`
	FromMany string `json:"fromMany"` // how many point at one
	ToOne    string `json:"toOne"`    // how many each points at
}

// erd prints every entity and relationship for the editor to draw.
func erd(root string, out io.Writer) error {
	var files []*parser.File
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".entity.vf") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		file, err := parser.Parse(path, string(src))
		if err != nil {
			return err
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		return err
	}
	m, _, err := model.Build(files)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(drawing(m))
}

func drawing(m *model.Model) diagram {
	out := diagram{Tables: []diagramTable{}, Links: []diagramLink{}}
	plural := map[string]string{}
	column := func(f parser.Field) diagramColumn {
		kind := f.Type
		if kind == "enums" {
			kind = strings.Join(f.Values, " | ")
		}
		return diagramColumn{Name: f.Name, Type: kind, Optional: f.Optional}
	}
	id := diagramColumn{Name: "id", Type: "number", Key: "PK"}
	for _, e := range m.Entities {
		plural[e.Name] = e.Plural
		t := diagramTable{ID: e.Name, Title: e.Name, Columns: []diagramColumn{id}}
		for _, f := range e.Fields {
			t.Columns = append(t.Columns, column(f))
		}
		for _, r := range e.References {
			t.Columns = append(t.Columns, diagramColumn{Name: r.Name, Type: r.Target, Optional: r.Optional, Key: "FK"})
			link := diagramLink{From: e.Name, To: r.Target, Label: r.Name, FromMany: "0..*", ToOne: "1"}
			if r.AtLeastOne {
				link.FromMany = "1..*"
			}
			if r.Optional {
				link.ToOne = "0..1"
			}
			out.Links = append(out.Links, link)
		}
		out.Tables = append(out.Tables, t)
	}
	for _, pair := range m.ManyToMany {
		name := plural[pair.A] + " + " + plural[pair.B]
		t := diagramTable{ID: pair.A + "+" + pair.B, Title: name, Junction: true}
		for _, side := range []struct {
			entity string
			need   bool
		}{{pair.A, pair.NeedA}, {pair.B, pair.NeedB}} {
			t.Columns = append(t.Columns, diagramColumn{Name: side.entity, Type: side.entity, Key: "FK"})
			link := diagramLink{From: t.ID, To: side.entity, Label: side.entity, FromMany: "0..*", ToOne: "1"}
			out.Links = append(out.Links, link)
		}
		for _, f := range pair.Fields {
			t.Columns = append(t.Columns, column(f))
		}
		out.Tables = append(out.Tables, t)
	}
	return out
}
