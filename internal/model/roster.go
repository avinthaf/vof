package model

import (
	"cmp"
	"fmt"
	"slices"

	"vof/internal/parser"
)

// A Roster lists the records paired with one the caller names.
type Roster struct {
	Name, Path, Label string
	Line              int
	Group, Member     *Entity
	Pair              ManyToMany
	Field             parser.Field // the pair's value, shown with each record
	Default, Max      int
	Checks            []*Check
}

func (m *Model) addRoster(s *parser.Scenario, listed map[string]string, fail func(int, string, ...any)) {
	g := s.Get
	member, group := m.named(g.Entity), m.entity(g.Owner)
	switch {
	case member == nil:
		fail(g.Line, "unknown entity.%s: add its .entity.vf file", g.Entity)
		return
	case group == nil:
		fail(g.Line, "unknown entity.%s: add %s.entity.vf", g.Owner, g.Owner)
		return
	case m.SignIn == nil:
		fail(g.Line, `"get" needs an entity that authenticates`)
		return
	case g.Cursor || g.OrderBy != nil:
		fail(g.Line, `a list of members only takes "limit to page-size" yet`)
		return
	}
	pair := m.pairing(group.Name, member.Name)
	if pair == nil {
		fail(g.Line, "entity.%s and entity.%s need \"many\" of each other", group.Name, member.Name)
		return
	}
	i := slices.IndexFunc(pair.Fields, func(f parser.Field) bool { return f.Name == g.Role })
	if i < 0 {
		fail(g.Line, "this link has no %q", g.Role)
		return
	}
	f := pair.Fields[i]
	if f.Type != "enums" && f.Type != "text" {
		fail(g.Line, "only a text or enum value can be listed yet")
		return
	}
	if slices.ContainsFunc(member.Fields, func(x parser.Field) bool { return x.Name == f.Name }) ||
		member.reference(f.Name) {
		fail(g.Line, "entity.%s already has a %q of its own", member.Name, f.Name)
		return
	}
	// The space keeps this apart from the other lists of the entity.
	key := member.Name + " in " + group.Name
	if first, ok := listed[key]; ok {
		fail(g.Line, "only one list of an entity.%s's %s yet, see %s", group.Name, member.Plural, first)
		return
	}
	listed[key] = s.Path

	out := &Roster{Name: s.Name, Path: s.Path, Label: s.Label, Line: g.Line, Group: group, Member: member,
		Pair: *pair, Field: f, Max: cmp.Or(g.Max, largestPage)}
	out.Default = cmp.Or(g.Default, min(defaultPage, out.Max))
	if out.Default > out.Max {
		fail(g.Line, "the default page size %d is larger than the most, %d", out.Default, out.Max)
		return
	}
	for _, check := range s.Checks {
		if check.Each || check.Field == "" || check.Target != group.Name {
			fail(check.Line, "a list of members can only check \"current entity.%s has <field> in entity.%s\" yet",
				m.SignIn.Name, group.Name)
			return
		}
		one := &Check{Line: check.Line}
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
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s:%d: nothing is checked, so anyone signed in can list the %s of any %s",
			s.Path, g.Line, member.Plural, group.Name))
	}
	m.Rosters = append(m.Rosters, out)
}

// reference reports a link of this name.
func (e *Entity) reference(name string) bool {
	return slices.ContainsFunc(e.References, func(r Reference) bool { return r.Name == name })
}
