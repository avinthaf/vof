package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"vof/internal/generate"
	"vof/internal/model"
	"vof/internal/parser"
)

// The diagram is made of tables, as the database has them.
type diagram struct {
	Schemas []string       `json:"schemas"` // the app's own, then "system"
	Tables  []diagramTable `json:"tables"`
	Links   []diagramLink  `json:"links"`
}

type diagramTable struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Schema   string          `json:"schema"`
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

	About []string `json:"about"` // the link in plain sentences
}

// addDiagram makes the diagram file beside the specs.
// One that is already there is left alone, as it holds your layout.
func addDiagram(root string, out io.Writer) error {
	path := filepath.Join(root, diagramFile)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString("# VOF diagram. Open it to zoom, pan and drag the boxes.\n" +
		"# The tables come from your entity files. Only positions are kept here.\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	fmt.Fprintln(out, "wrote", path)
	return nil
}

// erd prints every entity and relationship for the editor to draw.
func erd(root string, out io.Writer) error {
	var files []*parser.File
	var scenarios []*parser.Scenario
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".entity.vf") && !strings.HasSuffix(path, ".scenario.vf") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// A half-written scenario must not blank the diagram.
		if strings.HasSuffix(path, ".scenario.vf") {
			if s, err := parser.ParseScenario(path, string(src)); err == nil {
				scenarios = append(scenarios, s)
			}
			return nil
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
	// Scenarios only add system tables here. "voc check" reports their errors.
	_ = m.AddScenarios(scenarios)
	full, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	d := drawing(m)
	d.addSystem(filepath.Base(full), generate.SchemaOf(m))
	return json.NewEncoder(out).Encode(d)
}

// addSystem puts your tables under the app's name.
// The tables voc makes for itself go under "system".
func (d *diagram) addSystem(app string, s *generate.Schema) {
	d.Schemas = []string{app}
	for i := range d.Tables {
		d.Tables[i].Schema = app
	}
	ids := map[string]string{} // by database name
	for _, t := range d.Tables {
		ids[t.ID] = t.ID
	}
	var system []generate.Table
	for _, t := range s.Tables {
		if strings.HasPrefix(t.Name, "vof_") || strings.HasSuffix(t.Label, " history") {
			system = append(system, t)
		}
	}
	if len(system) == 0 {
		return
	}
	d.Schemas = append(d.Schemas, "system")
	for _, t := range system {
		table := diagramTable{ID: t.Name, Title: t.Name, Schema: "system"}
		for _, c := range t.Columns {
			column := diagramColumn{Name: c.Name, Type: c.Type, Optional: !c.NotNull && c.Key == ""}
			switch {
			case c.Key != "" && strings.Contains(c.Key, "PRIMARY KEY"):
				column.Key = "PK"
			case c.References != "":
				column.Key = "FK"
				// Only sign-in points out of the system tables.
				target := strings.TrimSuffix(c.Name, "_id")
				d.Links = append(d.Links, diagramLink{From: t.Name, To: ids[target], Label: c.Name,
					FromMany: "0..*", ToOne: "1", About: []string{
						fmt.Sprintf("One %s may have many sessions.", target),
						fmt.Sprintf("Each session has one %s.", target)}})
			}
			table.Columns = append(table.Columns, column)
		}
		d.Tables = append(d.Tables, table)
	}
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
			link.About = describe(e.Name, e.Plural, r)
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
			link := diagramLink{From: t.ID, To: side.entity, Label: side.entity, FromMany: "0..*", ToOne: "1",
				About: describePair(pair, plural)}
			out.Links = append(out.Links, link)
		}
		for _, f := range pair.Fields {
			t.Columns = append(t.Columns, column(f))
		}
		out.Tables = append(out.Tables, t)
	}
	// Pairs of one kind get their own table, with an end for each column.
	for _, pair := range m.Selves {
		name := plural[pair.A] + " + " + plural[pair.A]
		t := diagramTable{ID: pair.A + "+" + pair.A, Title: name, Junction: true}
		about := []string{fmt.Sprintf("One %s may link to many other %s.", pair.A, plural[pair.A])}
		about = append(about, describePair(pair, plural)[2:]...)
		for _, side := range []string{pair.A, "other " + pair.A} {
			t.Columns = append(t.Columns, diagramColumn{Name: side, Type: pair.A, Key: "FK"})
			out.Links = append(out.Links, diagramLink{From: t.ID, To: pair.A, Label: side,
				FromMany: "0..*", ToOne: "1", About: about})
		}
		for _, f := range pair.Fields {
			t.Columns = append(t.Columns, column(f))
		}
		out.Tables = append(out.Tables, t)
	}
	return out
}

// describe says a link from both ends.
func describe(name, plural string, r model.Reference) []string {
	role := ""
	if r.Name != r.Target {
		role = ", as its " + r.Name
	}
	has, holds := "may have", "has"
	if r.AtLeastOne {
		has = "has"
	}
	if r.Optional {
		holds = "may have"
	}
	return []string{
		fmt.Sprintf("One %s %s many %s%s.", r.Target, has, plural, role),
		fmt.Sprintf("Each %s %s one %s.", name, holds, r.Name),
	}
}

// describePair says a many-to-many link, and what each pair keeps.
func describePair(pair model.ManyToMany, plural map[string]string) []string {
	side := func(one, other string, need bool) string {
		has := "may have"
		if need {
			has = "has"
		}
		return fmt.Sprintf("One %s %s many %s.", one, has, plural[other])
	}
	out := []string{side(pair.A, pair.B, pair.NeedA), side(pair.B, pair.A, pair.NeedB)}
	for _, f := range pair.Fields {
		kind := f.Type
		if kind == "enums" {
			kind = strings.Join(f.Values, " or ")
		}
		out = append(out, fmt.Sprintf("Each pair keeps a %s: %s.", f.Name, kind))
	}
	return out
}
