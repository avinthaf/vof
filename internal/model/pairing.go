package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"vof/internal/parser"
)

// A Pairing is a request that adds two records to a many-to-many link,
// or changes the values of a pair already there.
type Pairing struct {
	Name, Path    string
	Line          int
	Pair          ManyToMany
	Group, Member *Entity // "link entity.<group> to entity.<member>"
	Field         *parser.Field
	Value         string // fixed, or empty when the caller sends it
	Param         bool   // the caller sends the value, as new-<field>
	Checks        []*PairCheck
}

// A PairCheck is one of three questions: about the caller, about
// the member's own link, or about what the member already holds.
type PairCheck struct {
	// Caller holds a membership check on the signed-in user.
	Caller *Check
	// Mine and Theirs are the member's and group's links that must match.
	Mine, Theirs *Reference
	// Value and Param say which pair must not be there already.
	Value   string
	Param   bool
	Message []Part
	Line    int
}

// Absent reports a "has no <field>" check on the member.
func (c *PairCheck) Absent() bool { return c.Caller == nil && c.Mine == nil }

func (m *Model) addPairing(s *parser.Scenario, taken map[string]string, fail func(int, string, ...any)) {
	line := s.Links[0]
	if len(s.Others) > 0 {
		fail(s.Others[0].Line, "only \"update\" can have several blocks in one file yet")
		return
	}
	p := &Pairing{Name: s.Name, Path: s.Path, Line: line.Line,
		Group: m.entity(line.Left.Entity), Member: m.entity(line.Right.Entity)}
	switch {
	case m.SignIn == nil:
		fail(line.Line, "a link request needs an entity that authenticates")
		return
	case line.Left.Current || line.Right.Current:
		fail(line.Line, "a link on its own joins two records the caller names, so leave out \"current\"")
		return
	case p.Group == nil || p.Member == nil:
		fail(line.Line, "unknown entity: add its .entity.vf file")
		return
	case line.Via != "":
		fail(line.Line, "\"via\" does not apply to a many-to-many link")
		return
	}
	pair := m.pairing(p.Group.Name, p.Member.Name)
	if pair == nil {
		fail(line.Line, "entity.%s and entity.%s need \"many\" of each other", p.Group.Name, p.Member.Name)
		return
	}
	p.Pair = *pair
	key := pair.A + " " + pair.B
	if first, ok := taken[key]; ok {
		fail(line.Line, "only one link request for these two yet, see %s", first)
		return
	}
	taken[key] = s.Path
	if err := p.values(line); err != nil {
		fail(line.Line, "%v", err)
		return
	}
	for _, check := range s.Checks {
		c, err := m.pairCheck(p, check)
		if err != nil {
			fail(check.Line, "%v", err)
			continue
		}
		p.Checks = append(p.Checks, c)
	}
	if !slices.ContainsFunc(p.Checks, func(c *PairCheck) bool { return c.Caller != nil }) {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s:%d: the caller is not checked, so anyone signed in can do this",
			s.Path, line.Line))
	}
	m.Pairings = append(m.Pairings, p)
}

// values reads "with <field> ..." on the link line.
func (p *Pairing) values(line parser.LinkLine) error {
	if len(line.With) > 1 {
		return errors.New("a link request sets one value for now")
	}
	for _, set := range line.With {
		i := slices.IndexFunc(p.Pair.Fields, func(f parser.Field) bool { return f.Name == set.Field })
		if i < 0 {
			return fmt.Errorf("this link has no %q", set.Field)
		}
		f := p.Pair.Fields[i]
		if f.Type != "enums" && f.Type != "text" {
			return errors.New("only a text or enum value can be set on a link request yet")
		}
		p.Field, p.Value, p.Param = &f, set.Value, set.Param
		if !set.Param {
			if set.Value == "" {
				return fmt.Errorf("%q needs a value", set.Field)
			}
			if err := fits(f, set.Value); err != nil {
				return err
			}
		}
	}
	for _, f := range p.Pair.Fields {
		if (p.Field == nil || f.Name != p.Field.Name) && !f.Optional && f.Default == nil {
			return fmt.Errorf("add \"with %s\": it is required and has no default", f.Name)
		}
	}
	return nil
}

func (m *Model) pairCheck(p *Pairing, check parser.Check) (*PairCheck, error) {
	out := &PairCheck{Line: check.Line}
	if check.Free {
		return nil, fmt.Errorf("\"has no entity.%s\" does not apply to a many-to-many link", check.Target)
	}
	message := check.Message
	switch {
	case check.Subject == "" && check.Field != "":
		c := &Check{Line: check.Line}
		if check.Target != p.Group.Name {
			return nil, fmt.Errorf("check the caller in entity.%s", p.Group.Name)
		}
		if err := m.memberships(c, check); err != nil {
			return nil, err
		}
		var err error
		c.Message, err = m.plain(message)
		out.Caller, out.Message = c, c.Message
		return out, err
	case check.Subject != p.Member.Name:
		return nil, fmt.Errorf("a link request checks \"current entity.%s\" or \"entity.%s\"", m.SignIn.Name, p.Member.Name)
	case check.TargetLink != "":
		if check.Target != p.Group.Name {
			return nil, fmt.Errorf("compare with entity.%s.<link>", p.Group.Name)
		}
		var theirs *Reference
		for _, r := range p.Group.References {
			if r.Name == check.TargetLink {
				theirs = &r
			}
		}
		if theirs == nil {
			return nil, fmt.Errorf("entity.%s has no link called %q", p.Group.Name, check.TargetLink)
		}
		var mine []Reference
		for _, r := range p.Member.References {
			if r.Target == theirs.Target {
				mine = append(mine, r)
			}
		}
		if len(mine) != 1 {
			return nil, fmt.Errorf("entity.%s needs exactly one link to entity.%s", p.Member.Name, theirs.Target)
		}
		out.Mine, out.Theirs = &mine[0], theirs
	default:
		if check.Target != p.Group.Name {
			return nil, fmt.Errorf("check entity.%s in entity.%s", p.Member.Name, p.Group.Name)
		}
		i := slices.IndexFunc(p.Pair.Fields, func(f parser.Field) bool { return f.Name == check.Field })
		if i < 0 {
			return nil, fmt.Errorf("this link has no %q", check.Field)
		}
		out.Value, out.Param = check.Value, check.Param
		switch {
		case check.Param && (!p.Param || p.Field.Name != check.Field || check.ParamName != check.Field):
			return nil, fmt.Errorf("new-%s is not sent: add \"with %s new-%s\" to the link line", check.Field, check.Field, check.Field)
		case !check.Param && check.Value != "":
			if err := fits(p.Pair.Fields[i], check.Value); err != nil {
				return nil, err
			}
		}
	}
	parts, err := pairMessage(p, message)
	out.Message = parts
	return out, err
}

// pairMessage reads a message that may quote the value sent.
func pairMessage(p *Pairing, text string) ([]Part, error) {
	var parts []Part
	name := ""
	if p.Param {
		name = "{new-" + p.Field.Name + "}"
	}
	for i, piece := range splitOn(text, name) {
		if i > 0 {
			parts = append(parts, Part{Param: p.Field.Name})
		}
		if strings.Contains(piece, "{") {
			return nil, fmt.Errorf("only {new-<field>} can be filled in here, found %q", piece)
		}
		if piece != "" {
			parts = append(parts, Part{Text: piece})
		}
	}
	return parts, nil
}

func splitOn(text, sep string) []string {
	if sep == "" {
		return []string{text}
	}
	return strings.Split(text, sep)
}
