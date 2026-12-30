package model

import (
	"cmp"
	"fmt"
	"slices"

	"vof/internal/parser"
)

// Page sizes used when a "get" file states none.
const (
	defaultPage = 20
	largestPage = 100
)

// List is a scenario that returns the caller's records.
type List struct {
	Name string
	Path string
	// Where each part was written. The last three may be 0.
	Line, LimitLine, CursorLine, OrderLine int
	Entity                                 *Entity
	Owner                                  Reference // the link of each record that must match
	// Through is the signed-in record's link to the same entity.
	// Nil means Owner points at the signed-in record itself.
	Through      *Reference
	OrderBy      *parser.Field // nil orders by ID
	Descending   bool
	Default, Max int
	Cursor       bool
}

func (m *Model) addList(s *parser.Scenario, listed map[string]string, fail func(int, string, ...any)) {
	g := s.Get
	i := slices.IndexFunc(m.Entities, func(e *Entity) bool { return e.Plural == g.Entity || e.Name == g.Entity })
	if i < 0 {
		fail(g.Line, "unknown entity.%s: add its .entity.vf file", g.Entity)
		return
	}
	e := m.Entities[i]
	if first, ok := listed[e.Name]; ok {
		fail(g.Line, "only one get scenario per entity yet, see %s", first)
		return
	}
	listed[e.Name] = s.Path

	through, err := m.through(g.Owner)
	if err != nil {
		fail(g.Line, "%v", err)
		return
	}
	found := linksTo(e, g.Owner)
	if g.Via != "" {
		found = slices.DeleteFunc(found, func(r Reference) bool { return r.Name != g.Via })
	}
	switch {
	case len(found) == 0:
		fail(g.Line, "entity.%s has no such link to entity.%s", e.Name, g.Owner)
		return
	case len(found) > 1:
		fail(g.Line, "several links fit, so pick one with \"via entity.%s.<link>\"", e.Name)
		return
	}

	l := &List{Name: s.Name, Path: s.Path, Line: g.Line, LimitLine: g.LimitLine,
		CursorLine: g.CursorLine, OrderLine: g.OrderLine, Entity: e, Owner: found[0], Through: through, Cursor: g.Cursor,
		Descending: g.Descending, Default: g.Default, Max: cmp.Or(g.Max, largestPage)}
	l.Default = cmp.Or(l.Default, min(defaultPage, l.Max))
	if l.Default > l.Max {
		fail(g.Line, "the default page size %d is larger than the most, %d", l.Default, l.Max)
		return
	}
	if g.OrderBy == nil {
		l.Descending = true // newest first
	} else if err := l.order(*g.OrderBy); err != nil {
		fail(g.Line, "%v", err)
		return
	}
	m.Lists = append(m.Lists, l)
}

func (l *List) order(path parser.Path) error {
	e := l.Entity
	if path.Entity != e.Name || len(path.Names) != 1 {
		return fmt.Errorf("order by a field of entity.%s", e.Name)
	}
	i := slices.IndexFunc(e.Fields, func(f parser.Field) bool { return f.Name == path.Names[0] })
	switch {
	case i < 0:
		return fmt.Errorf("entity.%s has no field %q", e.Name, path.Names[0])
	case e.Fields[i].Optional:
		return fmt.Errorf("ordering by the optional field %q is not supported yet", path.Names[0])
	}
	l.OrderBy = &e.Fields[i]
	return nil
}
