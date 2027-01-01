package model

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"vof/internal/parser"
)

// Reaction creates a record after a field or link of another one is set.
// A worker runs it from the outbox.
type Reaction struct {
	Name     string
	Path     string
	Line     int
	On       *Entity // the entity being watched
	Watch    Source
	Compares []Compare
	Create   *Entity
	Values   []Value
}

// Source is a value of the watched record, saved with the event.
type Source struct {
	Link  *Reference // set when the value is this link, or is read through it
	Field *parser.Field
	// Through means Field belongs to the record behind Link.
	Through bool
}

// IsLink reports whether the value is the ID in a link.
func (s Source) IsLink() bool { return s.Link != nil && !s.Through }

// Compare is one check: the two sides are, or are not, the same.
type Compare struct {
	Left, Right Source
	Not         bool
	Line        int
}

// Value sets one field or link of the new record.
type Value struct {
	Field *parser.Field // nil for a link
	Link  *Reference
	From  *Source // a copied value, or nil for Parts
	Parts []Text
	Line  int
}

// Text is a piece of a quoted value: plain words, or a value to fill in.
type Text struct {
	Plain  string
	Source *Source
}

var textual = []string{"text", "email", "enums", "number"}

func (m *Model) source(path parser.Path, on *Entity) (Source, error) {
	var out Source
	if path.Entity != on.Name {
		return out, fmt.Errorf("%s: this file is about entity.%s", path, on.Name)
	}
	name := path.Names[0]
	if i := slices.IndexFunc(on.Fields, func(f parser.Field) bool { return f.Name == name }); i >= 0 {
		if len(path.Names) > 1 {
			return out, fmt.Errorf("%s: %q is not a link", path, name)
		}
		if on.Fields[i].Type == "secret" {
			return out, fmt.Errorf("%s: a secret cannot be copied", path)
		}
		out.Field = &on.Fields[i]
		return out, nil
	}
	i := slices.IndexFunc(on.References, func(r Reference) bool { return r.Name == name })
	if i < 0 {
		return out, fmt.Errorf("%s: entity.%s has no field or link called %q", path, on.Name, name)
	}
	out.Link = &on.References[i]
	if len(path.Names) == 1 {
		return out, nil
	}
	other := m.entity(out.Link.Target)
	j := slices.IndexFunc(other.Fields, func(f parser.Field) bool { return f.Name == path.Names[1] })
	if j < 0 {
		return out, fmt.Errorf("%s: entity.%s has no field %q", path, other.Name, path.Names[1])
	}
	out.Field, out.Through = &other.Fields[j], true
	return out, nil
}

// addReaction runs after the request scenarios, so it knows what they change.
func (m *Model) addReaction(s *parser.Scenario, fail func(int, string, ...any)) {
	w := s.When
	on := m.entity(w.Watch.Entity)
	create := m.entity(w.Entity)
	for _, name := range []struct {
		written string
		found   *Entity
	}{{w.Watch.Entity, on}, {w.Entity, create}} {
		if name.found == nil {
			fail(w.Line, "unknown entity.%s: add %s.entity.vf", name.written, name.written)
			return
		}
	}

	r := &Reaction{Name: s.Name, Path: s.Path, Line: w.Line, On: on, Create: create}
	var err error
	if r.Watch, err = m.source(w.Watch, on); err != nil {
		fail(w.Line, "%v", err)
		return
	}
	ok := true
	source := func(line int, path parser.Path) Source {
		out, err := m.source(path, on)
		if err == nil && !out.IsLink() && !slices.Contains(textual, out.Field.Type) {
			err = fmt.Errorf("%s: %s values cannot be used here yet", path, out.Field.Type)
		}
		if err != nil {
			ok = false
			fail(line, "%v", err)
		}
		return out
	}

	for _, c := range w.Compares {
		left, right := source(c.Line, c.Left), source(c.Line, c.Right)
		if !ok {
			return
		}
		if left.IsLink() != right.IsLink() || left.IsLink() && left.Link.Target != right.Link.Target {
			fail(c.Line, "%s and %s cannot be compared", c.Left, c.Right)
			return
		}
		r.Compares = append(r.Compares, Compare{left, right, c.Not, c.Line})
	}

	set := map[string]bool{}
	for _, a := range w.Values {
		if set[a.Name] {
			fail(a.Line, "%q is set twice", a.Name)
			return
		}
		set[a.Name] = true
		value, err := m.value(a, r, func(p parser.Path) Source { return source(a.Line, p) })
		if !ok {
			return
		}
		if err != nil {
			fail(a.Line, "%v", err)
			return
		}
		value.Line = a.Line
		r.Values = append(r.Values, value)
	}

	for _, f := range create.Fields {
		if !set[f.Name] && !f.Optional && f.Default == nil && f.Type != "secret" {
			fail(w.Line, "nothing sets the required field %q of entity.%s", f.Name, create.Name)
		}
		if f.Unique && set[f.Name] {
			fail(w.Line, "setting the unique field %q here is not supported yet", f.Name)
		}
	}
	for _, l := range create.References {
		if !set[l.Name] && !l.Optional {
			fail(w.Line, "nothing sets the required link %q of entity.%s", l.Name, create.Name)
		}
	}
	switch {
	case len(create.Rules) > 0:
		fail(w.Line, "entity.%s has rules, which \"when\" cannot check yet", create.Name)
	case create.SignIn != "":
		fail(w.Line, "a \"when\" file cannot create entity.%s, which signs in", create.Name)
	}
	m.watched(r, w.Line, fail)
	m.Reactions = append(m.Reactions, r)
}

// value checks one "name = value" line.
func (m *Model) value(a parser.Assign, r *Reaction, source func(parser.Path) Source) (Value, error) {
	var out Value
	create := r.Create
	if i := slices.IndexFunc(create.References, func(l Reference) bool { return l.Name == a.Name }); i >= 0 {
		out.Link = &create.References[i]
		if a.Text != nil {
			return out, fmt.Errorf("%q is a link, so copy one such as %s", a.Name, r.Watch.example(r.On))
		}
		from := source(a.From)
		if from.Link == nil && from.Field == nil {
			return out, nil // already reported
		}
		if !from.IsLink() || from.Link.Target != out.Link.Target {
			return out, fmt.Errorf("%q needs a link to entity.%s", a.Name, out.Link.Target)
		}
		// Only the watched link is sure to be set.
		watched := r.Watch.IsLink() && r.Watch.Link.Name == from.Link.Name
		if !out.Link.Optional && from.Link.Optional && !watched {
			return out, fmt.Errorf("%q is required, but %s may be empty", a.Name, a.From)
		}
		out.From = &from
		return out, nil
	}

	i := slices.IndexFunc(create.Fields, func(f parser.Field) bool { return f.Name == a.Name })
	if i < 0 {
		return out, fmt.Errorf("entity.%s has no field or link called %q", create.Name, a.Name)
	}
	out.Field = &create.Fields[i]
	f := out.Field
	if f.Type == "secret" {
		return out, fmt.Errorf("nothing sets %q: the app makes it", f.Name)
	}
	if f.AtLeast != nil {
		return out, fmt.Errorf("%q has an \"at least\" limit, which is not checked here yet", f.Name)
	}
	if a.Text == nil {
		a.Text = new("{" + a.From.String() + "}")
	}
	if f.Type == "enums" {
		if !slices.Contains(f.Values, *a.Text) {
			return out, fmt.Errorf("%q is not one of the values of %q", *a.Text, f.Name)
		}
		out.Parts = []Text{{Plain: *a.Text}}
		return out, nil
	}
	if f.Type != "text" && f.Type != "email" {
		return out, fmt.Errorf("setting a %s field here is not supported yet", f.Type)
	}

	longest, last, text := 0, 0, *a.Text
	plain := func(s string) {
		if s != "" {
			out.Parts = append(out.Parts, Text{Plain: s})
			longest += utf8.RuneCountInString(s)
		}
	}
	for _, at := range placeholder.FindAllStringSubmatchIndex(text, -1) {
		plain(text[last:at[0]])
		last = at[1]
		path, ok := parser.ParsePath(text[at[2]:at[3]])
		if !ok {
			return out, fmt.Errorf("write {entity.%s.<field>}, not {%s}", r.On.Name, text[at[2]:at[3]])
		}
		from := source(path)
		if from.Link == nil && from.Field == nil {
			return out, nil
		}
		if from.IsLink() {
			return out, fmt.Errorf("%s is a whole record, so name a field, such as %s.name", path, path)
		}
		out.Parts = append(out.Parts, Text{Source: &from})
		if from.Field.AtMost == nil || longest < 0 {
			longest = -1
		} else {
			longest += *from.Field.AtMost
		}
	}
	plain(text[last:])
	if f.AtMost != nil && (longest < 0 || longest > *f.AtMost) {
		return out, fmt.Errorf("this may not fit in %q, which allows %d characters", f.Name, *f.AtMost)
	}
	return out, nil
}

func (s Source) example(on *Entity) string {
	if s.IsLink() {
		return "entity." + on.Name + "." + s.Link.Name
	}
	return "entity." + on.Name + ".<link>"
}

// watched checks that requests can set the watched value, and that no chain forms.
func (m *Model) watched(r *Reaction, line int, fail func(int, string, ...any)) {
	name := ""
	if r.Watch.IsLink() {
		name = r.Watch.Link.Name
	} else {
		name = r.Watch.Field.Name
	}
	for _, c := range m.Creates {
		for _, b := range c.Back {
			if m.SignIn == r.On && b.Reference.Name == name {
				fail(line, "%s also sets this with \"link\", which does not fire yet", c.Name)
			}
		}
	}
	sends := func(c *Create) bool {
		return c.Entity == r.On && (slices.ContainsFunc(c.Fields, func(f Field) bool { return f.Name == name }) ||
			slices.ContainsFunc(c.References, func(l Link) bool { return l.Name == name }) ||
			slices.ContainsFunc(c.Own, func(o Own) bool { return o.Name == name }))
	}
	if !slices.ContainsFunc(m.Creates, sends) &&
		!slices.ContainsFunc(m.Updates, func(u *Update) bool { return u.Entity == r.On && u.Sends(name) }) {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s: nothing sets %q yet, so this never runs",
			strings.TrimSpace(r.Name), name))
	}
}

// chains stops one "when" file from setting off another.
func (m *Model) chains(fail func(*Reaction)) {
	for _, r := range m.Reactions {
		if slices.ContainsFunc(m.Reactions, func(o *Reaction) bool { return o.On == r.Create }) {
			fail(r)
		}
	}
}

// Name is the field or link a source starts from.
func (s Source) Name() string {
	if s.Link != nil {
		return s.Link.Name
	}
	return s.Field.Name
}

// Name is the field or link being set.
func (v Value) Name() string {
	if v.Field != nil {
		return v.Field.Name
	}
	return v.Link.Name
}
