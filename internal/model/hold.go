package model

import (
	"errors"
	"fmt"
	"slices"

	"vof/internal/parser"
)

// A Hold asks for a value of the caller, or of those beside them.
type Hold struct {
	Field parser.Field
	Value string
	// Nobody passes when no record beside the caller has the value.
	Nobody bool
	Among  *Reference // the caller's link that says who is beside them
}

// A SetValue changes one field of the signed-in record.
type SetValue struct {
	Field parser.Field
	Value string
	Line  int
}

// holding reports a check about values on signed-in records themselves.
func (m *Model) holding(check parser.Check) bool {
	return m.SignIn != nil && check.Field != "" &&
		slices.ContainsFunc(append([]parser.Check{check}, check.Or...), func(c parser.Check) bool {
			if c.Target == "" {
				return true
			}
			own := c.Nobody || slices.ContainsFunc(m.SignIn.Fields, func(f parser.Field) bool { return f.Name == c.Field })
			return own && c.Current == m.SignIn.Name && m.pairing(c.Current, c.Target) == nil
		})
}

// settable finds a field of the signed-in record that takes this value.
func (m *Model) settable(name, value string) (parser.Field, error) {
	me := m.SignIn
	i := slices.IndexFunc(me.Fields, func(f parser.Field) bool { return f.Name == name })
	if i < 0 {
		return parser.Field{}, fmt.Errorf("entity.%s has no field %q", me.Name, name)
	}
	f := me.Fields[i]
	if f.Type != "enums" && f.Type != "text" {
		return f, errors.New("only a text or enum value works here yet")
	}
	if value == "" {
		return f, fmt.Errorf("%q needs a value", name)
	}
	return f, fits(f, value)
}

// holdCheck fills a check about the caller's values, for a create.
func (m *Model) holdCheck(out *Check, check parser.Check, c *Create) error {
	me := m.SignIn
	for _, one := range append([]parser.Check{check}, check.Or...) {
		if one.Current != me.Name {
			return fmt.Errorf("this check reads entity.%s, the one who signs in", me.Name)
		}
		f, err := m.settable(one.Field, one.Value)
		if err != nil {
			return err
		}
		hold := Hold{Field: f, Value: one.Value, Nobody: one.Nobody}
		// "in entity.team" means the one the caller is linked to.
		if one.Target != "" {
			path, err := m.through(one.Target)
			if err != nil {
				return err
			}
			if path == nil {
				return fmt.Errorf("name what they share, such as \"no entity.%s has %s in entity.team\"", me.Name, f.Name)
			}
			// With no link nobody is beside them, so anyone would pass.
			guarded := slices.ContainsFunc(c.Checks, func(x *Check) bool {
				return x.Mine.Name == path.Name && !x.Absent && x.Sent == nil && x.Record == nil
			})
			if path.Optional && !guarded {
				return fmt.Errorf("first add \"check current entity.%s has one entity.%s\": it may have none",
					me.Name, path.Target)
			}
			if one.Nobody {
				hold.Among = path
			}
		}
		out.Holds = append(out.Holds, hold)
	}
	var err error
	out.Message, err = m.message(check.Message)
	return err
}

// sets reads each "update current ..." line of a create.
func (m *Model) sets(s *parser.Scenario, c *Create, fail func(int, string, ...any)) {
	for _, line := range s.Sets {
		if m.SignIn == nil || line.Entity != m.SignIn.Name || !line.Current || line.Param {
			fail(line.Line, "only \"current entity.%s\" can be updated here, with a fixed value", signInName(m))
			continue
		}
		f, err := m.settable(line.Field, line.Value)
		switch {
		case err != nil:
			fail(line.Line, "%v", err)
		case f.Unique || f.Name == m.SignIn.SignIn:
			fail(line.Line, "%q must stay different for each %s, so it cannot be set here", f.Name, m.SignIn.Name)
		case slices.ContainsFunc(m.SignIn.Log, func(l Logged) bool { return l.Name == f.Name }):
			fail(line.Line, "%q keeps a history, which is not recorded here yet", f.Name)
		case slices.ContainsFunc(c.Sets, func(x SetValue) bool { return x.Field.Name == f.Name }):
			fail(line.Line, "%q is set twice", f.Name)
		default:
			c.Sets = append(c.Sets, SetValue{f, line.Value, line.Line})
		}
	}
}
