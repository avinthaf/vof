package model

import (
	"fmt"
	"slices"

	"vof/internal/parser"
)

// Logged is one field or link whose changes are kept.
type Logged struct {
	Name  string
	Field *parser.Field // nil for a link
	Link  *Reference    // nil for a field
}

// Label is the field that names a record for people, or "".
func (m *Model) Label(e *Entity) string {
	for _, want := range []string{"name", "title", e.SignIn} {
		if slices.ContainsFunc(e.Fields, func(f parser.Field) bool { return f.Name == want }) {
			return want
		}
	}
	return ""
}

// addLogs resolves each "log" line. It runs after sign-in is known.
func (b *builder) addLogs(files []*parser.File, signedIn bool) {
	for _, f := range files {
		if f.Log == nil {
			continue
		}
		e := b.entities[f.Entity]
		at := fmt.Sprintf("%s:%d", f.Path, f.Log.Line)
		if !signedIn {
			b.fail(at, "a log records who made each change, so an entity must authenticate")
		}
		// The compiler writes this entity itself.
		if other, ok := b.entities[e.Name+"-log"]; ok {
			b.fail(at, "voc builds entity.%s from this line: delete %s.entity.vf", other.Name, other.Name)
		}
		e.LogCreation, e.LogDeletion = f.Log.Creation, f.Log.Deletion
		e.CreationLine, e.UpdatesLine, e.DeletionLine = f.Log.CreationLine, f.Log.UpdatesLine, f.Log.DeletionLine
		if f.Log.Creation && len(f.Log.Updates) == 0 {
			b.fail(at, "creation logs the fields of the \"updates in\" line, so add one")
		}
		for _, name := range f.Log.Updates {
			l := Logged{Name: name}
			if i := slices.IndexFunc(e.Fields, func(x parser.Field) bool { return x.Name == name }); i >= 0 {
				l.Field = new(e.Fields[i]) // a copy, as the list is sorted later
			} else if i := slices.IndexFunc(e.References, func(x Reference) bool { return x.Name == name }); i >= 0 {
				l.Link = new(e.References[i])
			} else {
				b.fail(at, "entity.%s has no field or link called %q", e.Name, name)
				continue
			}
			e.Log = append(e.Log, l)
		}
	}
}

// unlogged refuses requests that would change a logged record unseen.
func (m *Model) unlogged() []error {
	var errs []error
	// Deleting a record can remove or unlink others inside the database.
	for _, d := range m.Deletes {
		gone := []string{d.Entity.Name}
		for i := 0; i < len(gone); i++ {
			for _, e := range m.Entities {
				for _, r := range e.References {
					if r.Target != gone[i] || r.OnDelete == "block" {
						continue
					}
					removes := r.OnDelete == "delete"
					seen := slices.ContainsFunc(e.Log, func(l Logged) bool { return l.Name == r.Name })
					if removes && e.LogDeletion || !removes && seen {
						errs = append(errs, fmt.Errorf("%s: deleting entity.%s would change entity.%s without logging it",
							d.Name, d.Entity.Name, e.Name))
					}
					if removes && !slices.Contains(gone, e.Name) {
						gone = append(gone, e.Name)
					}
				}
			}
		}
	}
	for _, c := range m.Creates {
		for _, back := range c.Back {
			if slices.ContainsFunc(m.SignIn.Log, func(l Logged) bool { return l.Name == back.Reference.Name }) {
				errs = append(errs, fmt.Errorf("%s: its \"link\" line changes entity.%s.%s, which cannot be logged yet",
					c.Name, m.SignIn.Name, back.Reference.Name))
			}
		}
	}
	for _, c := range m.Creates {
		// The log needs someone to name, and nobody is signed in yet.
		if c.Entity.LogCreation && c.Password != "" {
			errs = append(errs, fmt.Errorf("%s: creating entity.%s happens before sign-in, so it cannot be logged",
				c.Name, c.Entity.Name))
		}
	}
	for _, r := range m.Reactions {
		if r.Create.LogCreation {
			errs = append(errs, fmt.Errorf("%s: entity.%s is created by a \"when\" file, so nobody can be logged",
				r.Name, r.Create.Name))
		}
	}
	for _, e := range m.Entities {
		unused := func(wanted, found bool, what, verb string) {
			if wanted && !found {
				m.Warnings = append(m.Warnings, fmt.Sprintf(
					"entity.%s logs %s, but no scenario %s it", e.Name, what, verb))
			}
		}
		unused(e.LogCreation, slices.ContainsFunc(m.Creates, func(c *Create) bool { return c.Entity == e }), "creation", "creates")
		unused(len(e.Log) > 0, slices.ContainsFunc(m.Updates, func(u *Update) bool { return u.Entity == e }), "updates", "updates")
		unused(e.LogDeletion, slices.ContainsFunc(m.Deletes, func(d *Delete) bool { return d.Entity == e }), "deletion", "deletes")
	}
	return errs
}
