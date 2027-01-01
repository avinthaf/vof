package model

import (
	"cmp"
	"errors"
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
	Label   string   // the block's "(NAME)", or empty
	Filters []*Check // "check each": only records that pass are listed
	Name    string
	Path    string
	// Where each part was written. The last three may be 0.
	Line, LimitLine, CursorLine, OrderLine int
	Entity                                 *Entity
	Owner                                  Reference // the link of each record that must match
	// Through is the signed-in record's link to the same entity.
	// Nil means Owner points at the signed-in record itself.
	Through      *Reference
	Named        bool          // the caller names the owner record
	Checks       []*Check      // membership checks on that record
	OrderBy      *parser.Field // nil orders by ID
	Descending   bool
	Default, Max int
	Cursor       bool // always: every list pages by cursor
}

func (m *Model) addList(s *parser.Scenario, listed map[string]string, fail func(int, string, ...any)) {
	g := s.Get
	e := m.named(g.Entity)
	if e == nil {
		fail(g.Line, "unknown entity.%s: add its .entity.vf file", g.Entity)
		return
	}
	if first, ok := listed[e.Name]; ok {
		fail(g.Line, "only one get scenario per entity yet, see %s", first)
		return
	}
	listed[e.Name] = s.Path

	var through *Reference
	switch {
	case !g.Named:
		var err error
		if through, err = m.through(g.Owner); err != nil {
			fail(g.Line, "%v", err)
			return
		}
		if i := slices.IndexFunc(s.Checks, func(c parser.Check) bool { return !c.Each }); i >= 0 {
			fail(s.Checks[i].Line, `"check" needs a list the caller names, such as "for entity.%s"`, g.Owner)
			return
		}
	case m.SignIn == nil:
		fail(g.Line, `"get" needs an entity that authenticates`)
		return
	case m.entity(g.Owner) == nil:
		fail(g.Line, "unknown entity.%s: add %s.entity.vf", g.Owner, g.Owner)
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
		CursorLine: g.CursorLine, OrderLine: g.OrderLine, Entity: e, Owner: found[0], Through: through, Cursor: true,
		Descending: g.Descending, Default: g.Default, Max: cmp.Or(g.Max, largestPage), Named: g.Named, Label: s.Label}
	for _, check := range s.Checks {
		if check.Each {
			one, err := m.filter(e, check)
			if err != nil {
				fail(check.Line, "%v", err)
				return
			}
			l.Filters = append(l.Filters, one)
			continue
		}
		if check.Field == "" || check.Target != g.Owner {
			fail(check.Line, "a list can only check \"current entity.%s has <field> in entity.%s\" yet", m.SignIn.Name, g.Owner)
			return
		}
		one := &Check{Line: check.Line}
		if err := m.memberships(one, check); err != nil {
			fail(check.Line, "%v", err)
			return
		}
		message, err := m.message(check.Message)
		if err != nil {
			fail(check.Line, "%v", err)
			return
		}
		one.Message = message
		l.Checks = append(l.Checks, one)
	}
	if l.Named && len(l.Checks)+len(l.Filters) == 0 {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s:%d: nothing is checked, so anyone can list the %s of any %s",
			s.Path, g.Line, e.Plural, g.Owner))
	}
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
	case e.Fields[i].Type == "secret":
		return fmt.Errorf("ordering by the secret %q is not possible", path.Names[0])
	case e.Fields[i].Optional:
		return fmt.Errorf("ordering by the optional field %q is not supported yet", path.Names[0])
	}
	l.OrderBy = &e.Fields[i]
	return nil
}

// named finds an entity by its name or plural.
func (m *Model) named(word string) *Entity {
	i := slices.IndexFunc(m.Entities, func(e *Entity) bool { return e.Plural == word || e.Name == word })
	if i < 0 {
		return nil
	}
	return m.Entities[i]
}

// filter reads a "check each": which of the records the caller may see.
func (m *Model) filter(e *Entity, check parser.Check) (*Check, error) {
	out := &Check{Line: check.Line}
	if check.Field == "" || check.Target != e.Name {
		return nil, fmt.Errorf("\"check each\" can only ask \"current entity.%s has <field> in entity.%s\" yet",
			m.SignIn.Name, e.Name)
	}
	if err := m.memberships(out, check); err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(out.Any(), func(one *Membership) bool { return !one.Nobody }) {
		return nil, errors.New("\"check each\" must ask about the current entity")
	}
	return out, nil
}

// A Single reads one record by its ID.
type Single struct {
	Name, Path, Label string
	Line              int
	Entity            *Entity
	Checks            []*Check
}

func (m *Model) addSingle(s *parser.Scenario, listed map[string]string, fail func(int, string, ...any)) {
	g := s.Get
	e := m.named(g.Entity)
	switch {
	case e == nil:
		fail(g.Line, "unknown entity.%s: add its .entity.vf file", g.Entity)
		return
	case m.SignIn == nil:
		fail(g.Line, `"get" needs an entity that authenticates`)
		return
	}
	// The space keeps this apart from the list of the same entity.
	if first, ok := listed[e.Name+" by id"]; ok {
		fail(g.Line, "only one \"by id\" per entity, see %s", first)
		return
	}
	listed[e.Name+" by id"] = s.Path

	out := &Single{Name: s.Name, Path: s.Path, Label: s.Label, Line: g.Line, Entity: e}
	for _, check := range s.Checks {
		if check.Each || check.Field == "" {
			fail(check.Line, "\"by id\" can only check \"current entity.%s has <field> in entity.<name>\" yet", m.SignIn.Name)
			return
		}
		one := &Check{Line: check.Line}
		// Another entity means the one this record links to.
		if check.Target != e.Name {
			links := linksTo(e, check.Target)
			if len(links) != 1 {
				fail(check.Line, "entity.%s needs exactly one link to entity.%s to check it", e.Name, check.Target)
				return
			}
			one.From = &links[0]
		}
		if err := m.memberships(one, check); err != nil {
			fail(check.Line, "%v", err)
			return
		}
		message, err := m.plain(check.Message)
		if err != nil {
			fail(check.Line, "%v", err)
			return
		}
		one.Message = message
		out.Checks = append(out.Checks, one)
	}
	if len(out.Checks) == 0 {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s:%d: nothing is checked, so anyone signed in can read any %s",
			s.Path, g.Line, e.Name))
	}
	m.Singles = append(m.Singles, out)
}

// plain reads a message that cannot fill anything in.
func (m *Model) plain(text string) ([]Part, error) {
	parts, err := m.message(text)
	if err == nil && slices.ContainsFunc(parts, func(p Part) bool { return p.Field != "" }) {
		err = errors.New("this message cannot fill in {...} yet")
	}
	return parts, err
}

// blockName names one request of a file that holds several. A plain list
// keeps the file's name, unless an earlier block has it.
func (m *Model) blockName(s parser.Scenario, taken map[string]string) string {
	g := s.Get
	e := m.named(g.Entity)
	switch {
	case e == nil:
		return s.Name
	case g.ByID:
		return "view-" + e.Name
	case g.Role != "":
		return "view-" + g.Owner + "-" + e.Plural
	case taken[s.Name] == s.Path:
		return "view-" + e.Plural
	}
	return s.Name
}
