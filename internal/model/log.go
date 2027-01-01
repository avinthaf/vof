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
	Pair  *ManyToMany   // set for a value kept with links to itself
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
			} else if pairs, ok := b.selves[e.Name]; ok && slices.ContainsFunc(pairs.Fields,
				func(x parser.Field) bool { return x.Name == name }) {
				pairs.A, pairs.B = e.Name, e.Name
				l.Pair = &pairs
				l.Field = new(pairs.Fields[slices.IndexFunc(pairs.Fields, func(x parser.Field) bool { return x.Name == name })])
			} else {
				b.fail(at, "entity.%s has no field or link called %q", e.Name, name)
				continue
			}
			e.Log = append(e.Log, l)
		}
	}
}

// LogsName reports whether changes to this field or link are kept.
func (e *Entity) LogsName(name string) bool {
	return slices.ContainsFunc(e.Log, func(l Logged) bool { return l.Name == name })
}

// recordsChange reports whether a request changes a logged value of the signed-in kind.
func (m *Model) recordsChange(e *Entity) bool {
	if e != m.SignIn {
		return false
	}
	return slices.ContainsFunc(m.Creates, func(c *Create) bool {
		return slices.ContainsFunc(c.Sets, func(s SetValue) bool { return e.LogsName(s.Field.Name) })
	}) || slices.ContainsFunc(m.Enrolments, func(x *Enrolment) bool { return e.LogsName(x.Field.Name) })
}

// unused warns about history that no request would write.
func (m *Model) unused() {
	for _, e := range m.Entities {
		warn := func(line int, wanted, found bool, what, verb string) {
			if wanted && !found {
				m.Warnings = append(m.Warnings, fmt.Sprintf(
					"%s:%d: entity.%s logs %s, but no scenario %s it", e.Path, line, e.Name, what, verb))
			}
		}
		warn(e.CreationLine, e.LogCreation, slices.ContainsFunc(m.Creates, func(c *Create) bool { return c.Entity == e }), "creation", "creates")
		warn(e.UpdatesLine, slices.ContainsFunc(e.Log, func(l Logged) bool { return l.Pair == nil }), slices.ContainsFunc(m.Updates, func(u *Update) bool { return u.Entity == e }) || m.recordsChange(e), "updates", "updates")
		warn(e.DeletionLine, e.LogDeletion, slices.ContainsFunc(m.Deletes, func(d *Delete) bool { return d.Entity == e }), "deletion", "deletes")
	}
}
