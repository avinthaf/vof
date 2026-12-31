package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"vof/internal/parser"
)

// An Enrolment links a person the caller names to the caller's own group,
// and sets one value on them.
type Enrolment struct {
	Name, Path string
	Line       int
	Group      *Entity
	Link       Reference // the person's link to the group
	Field      parser.Field
	Value      string // fixed, or empty when the caller sends it
	Param      bool   // the caller sends the value
	Sent       string // the value is sent as new-<Sent>
	Checks     []*EnrolCheck
}

// An EnrolCheck is about the caller, or about the person named.
type EnrolCheck struct {
	Caller *Check // nil for a check about the person
	// Free means the person is in no group. Same also allows the caller's.
	Free, Same bool
	// Otherwise the person must not already hold this value in the group.
	Value   string
	Param   bool
	Message []Part
	Line    int
}

func (m *Model) addEnrolment(s *parser.Scenario, fail func(int, string, ...any)) {
	link := s.Links[0]
	me := m.SignIn
	switch {
	case me == nil:
		fail(link.Line, "this needs an entity that authenticates")
		return
	case len(s.Others) > 0:
		fail(s.Others[0].Line, "only \"update\" can have several blocks in one file yet")
		return
	case link.Left.Current || !link.Right.Current || link.Left.Entity != me.Name:
		fail(link.Line, "write \"link entity.%s to current entity.<name>\"", me.Name)
		return
	case link.Via != "" || len(link.With) > 0 || m.pairing(me.Name, link.Right.Entity) != nil:
		fail(link.Line, "only a plain link, with no \"via\" or \"with\", works here yet")
		return
	case len(s.Sets) != 1:
		fail(s.Sets[1].Line, "one \"update\" line for now")
		return
	}
	path, err := m.through(link.Right.Entity)
	if err != nil || path == nil {
		fail(link.Line, "entity.%s needs one link to entity.%s", me.Name, link.Right.Entity)
		return
	}

	set := s.Sets[0]
	out := &Enrolment{Name: s.Name, Path: s.Path, Line: link.Line, Group: m.entity(path.Target), Link: *path,
		Value: set.Value, Param: set.Param, Sent: set.ParamName}
	i := slices.IndexFunc(me.Fields, func(f parser.Field) bool { return f.Name == set.Field })
	switch {
	case set.Current || set.Entity != me.Name:
		fail(set.Line, "update the entity.%s being linked, without \"current\"", me.Name)
		return
	case i < 0:
		fail(set.Line, "entity.%s has no field %q", me.Name, set.Field)
		return
	}
	out.Field = me.Fields[i]
	switch f := out.Field; {
	case f.Type != "enums" && f.Type != "text":
		fail(set.Line, "only a text or enum value works here yet")
		return
	case f.Unique || f.Name == me.SignIn:
		fail(set.Line, "%q must stay different for each %s, so it cannot be set here", f.Name, me.Name)
		return
	case !set.Param:
		if _, err := m.settable(f.Name, set.Value); err != nil {
			fail(set.Line, "%v", err)
			return
		}
	}
	if slices.ContainsFunc(me.Log, func(l Logged) bool { return l.Name == set.Field || l.Name == path.Name }) {
		fail(set.Line, "this keeps a history, which is not recorded here yet")
		return
	}

	// The caller's checks so far, which later ones may rely on.
	before := &Create{Entity: me}
	for _, check := range s.Checks {
		c, err := m.enrolCheck(out, check, before)
		if err != nil {
			fail(check.Line, "%v", err)
			return
		}
		out.Checks = append(out.Checks, c)
	}
	switch {
	case !slices.ContainsFunc(out.Checks, func(c *EnrolCheck) bool { return c.Free }):
		fail(link.Line, "add \"check entity.%s has no entity.%s\": moving is not decided yet", me.Name, path.Target)
		return
	case path.Optional && !slices.ContainsFunc(before.Checks, func(x *Check) bool {
		return x.Mine.Name == path.Name && !x.Absent
	}):
		fail(link.Line, "add \"check current entity.%s has one entity.%s\": it may have none", me.Name, path.Target)
		return
	}
	m.Enrolments = append(m.Enrolments, out)
}

func (m *Model) enrolCheck(e *Enrolment, check parser.Check, before *Create) (*EnrolCheck, error) {
	me := m.SignIn
	out := &EnrolCheck{Line: check.Line}
	var err error
	switch {
	case check.Subject == "":
		c := &Check{Line: check.Line, Absent: check.Absent}
		switch {
		case m.holding(check):
			err = m.holdCheck(c, check, before)
		case check.Field == "" && check.Record == "" && check.Link == "" && check.Current == me.Name:
			var path *Reference
			if path, err = m.through(check.Target); err == nil && path == nil {
				err = errors.New("this check reads a link, such as a team")
			}
			if err != nil {
				return nil, err
			}
			c.Mine = *path
			c.Message, err = m.plain(check.Message)
		default:
			return nil, fmt.Errorf("check the caller's link or values here, as in \"current entity.%s has one ...\"", me.Name)
		}
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(c.Message, func(p Part) bool { return p.Field != "" }) {
			return nil, errors.New("this message cannot fill in {current ...} yet")
		}
		before.Checks = append(before.Checks, c)
		out.Caller, out.Message = c, c.Message
		return out, nil
	case check.Subject != me.Name || check.Target != e.Link.Target:
		return nil, fmt.Errorf("check entity.%s against entity.%s", me.Name, e.Link.Target)
	case check.Free:
		out.Free, out.Same = true, check.Same
	case check.Absent && check.Field == e.Field.Name:
		out.Value, out.Param = check.Value, check.Param
		switch {
		case check.Param && (!e.Param || check.ParamName != e.Sent):
			return nil, fmt.Errorf("new-%s is not sent: the \"update\" line must use it too", check.ParamName)
		case !check.Param && check.Value == "":
			return nil, fmt.Errorf("say which %s", check.Field)
		case !check.Param:
			if err := fits(e.Field, check.Value); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("check that entity.%s has no entity.%s, or no %s of a value",
			me.Name, e.Link.Target, e.Field.Name)
	}
	name := ""
	if e.Param {
		name = "{new-" + e.Sent + "}"
	}
	for i, piece := range splitOn(check.Message, name) {
		if i > 0 {
			out.Message = append(out.Message, Part{Param: e.Field.Name})
		}
		if strings.Contains(piece, "{") {
			return nil, fmt.Errorf("only the value sent can be filled in here, found %q", piece)
		}
		if piece != "" {
			out.Message = append(out.Message, Part{Text: piece})
		}
	}
	return out, nil
}

// unheard refuses a change that a "when" file would not be told about.
func (m *Model) unheard() (errs []error) {
	for _, e := range m.Enrolments {
		for _, r := range m.Reactions {
			watched := r.Watch.Link != nil && r.Watch.Link.Name == e.Link.Name ||
				r.Watch.Field != nil && !r.Watch.Through && r.Watch.Field.Name == e.Field.Name
			if r.On == m.SignIn && watched {
				errs = append(errs, fmt.Errorf("%s:%d: %s watches this, which is not set off from here yet",
					e.Path, e.Line, r.Path))
			}
		}
	}
	return errs
}
