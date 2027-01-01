package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
)

// enrolment tests a request that adds a person to the caller's group.
func (w *writer) enrolment(e *model.Enrolment) {
	n, name := e.Name, exported(e.Name)
	key := func(parts ...any) string { return id(append([]any{"enrol", n}, parts...)...) }
	me, column := w.m.SignIn, ident(e.Field.Name)
	path := "/" + e.Link.Name + "/" + me.Plural

	// The value sent is not the usual one, so a test can see it arrive.
	value := e.Value
	if e.Param {
		value = "new"
		for _, v := range e.Field.Values {
			if e.Field.Default == nil || v != *e.Field.Default {
				value = v
				break
			}
		}
	}
	other := "old"
	if i := slices.IndexFunc(e.Field.Values, func(v string) bool { return v != value }); i >= 0 {
		other = e.Field.Values[i]
	}
	logged := isLogged(me, e.Field.Name)
	same := slices.ContainsFunc(e.Checks, func(c *model.EnrolCheck) bool { return c.Same })

	// arrange passes the caller's checks before "stop", with a person in no group.
	arrange := func(stop int, choose map[*model.Check]int) (*scene, *obj, *obj) {
		s := w.scene()
		group := s.new(e.Group.Name)
		s.me.links[e.Link.Name] = group
		for check, side := range choose {
			s.choose[check] = side
		}
		for i, c := range e.Checks {
			if c.Caller != nil && i < stop {
				s.meet(c.Caller, nil, nil, true)
			}
		}
		person := s.new(me.Name)
		person.links[e.Link.Name] = nil
		return s, group, person
	}
	body := func(person, sent string) string {
		values := map[string]string{lower(me.Name + "-id"): person}
		if e.Param {
			values[lower("new-"+e.Sent)] = strconv.Quote(sent)
		}
		return literal(values)
	}
	call := func(who, person, sent string) string {
		return fmt.Sprintf("a.call(%s, \"POST\", %q, %s)", who, path, body(person, sent))
	}
	holds := func(s *scene, person *obj, v string) string {
		return columnIs(me, s.ref(person), e.Field, strconv.Quote(v))
	}
	all := len(e.Checks)

	history := func(s *scene, person *obj) {
		if logged {
			s.add("%s", historyIs(me, s.ref(person), "me.id", e.Field.Name, other, value))
		}
	}

	s, group, person := arrange(all, nil)
	if logged {
		person.fields[column] = strconv.Quote(other)
	}
	s.add("%s.expect(204)", call("me", s.ref(person), value))
	history(s, person)
	s.add("%s", linkIs(me, s.ref(person), e.Link.Name, s.ref(group)))
	s.add("%s", holds(s, person, value))
	keys := []string{key("works")}
	if logged {
		keys = append(keys, key("log"))
	}
	w.test(s, name+"_Works", "Someone with none joins the caller's.", true, keys...)

	if same {
		s, group, person = arrange(all, nil)
		person.links[e.Link.Name] = group
		person.fields[column] = strconv.Quote(other)
		s.add("%s.expect(204)", call("me", s.ref(person), value))
		s.add("%s", holds(s, person, value))
		history(s, person)
		w.test(s, name+"_Changes", "Someone already there is changed.", true, key("changes"))
	}

	for i, c := range e.Checks {
		message := func() string {
			var out []string
			for _, part := range c.Message {
				if part.Param != "" {
					out = append(out, value)
					continue
				}
				out = append(out, part.Text)
			}
			return exact(strings.Join(out, ""))
		}
		if caller := c.Caller; caller != nil {
			for j := 1; j < len(caller.Holds); j++ {
				s, _, person := arrange(all, map[*model.Check]int{caller: j})
				s.add("%s.expect(204)", call("me", s.ref(person), value))
				w.test(s, name+"_"+holdName(caller.Holds[j]), "This way of passing works too.", true, key("or", i, j))
			}
			s, _, person := arrange(i, nil)
			status := "403"
			switch {
			case len(caller.Holds) > 0:
				if !s.meetHolds(caller, false) {
					w.cannot(key("check", i), "it cannot fail on its own")
					continue
				}
			case caller.Absent:
				status = "409"
			default:
				status = "409"
				s.me.links[caller.Mine.Name] = nil
			}
			s.add("%s.expect(%s, %s)", call("me", s.ref(person), value), status, message())
			s.add("%s", empty(me, s.ref(person), snake(e.Link.Name)+"_id"))
			w.test(s, name+"_"+describe(caller), "The check refuses, and nothing changes.", true, key("check", i))
			continue
		}
		s, group, person := arrange(all, nil)
		test := "InAnother" + exported(e.Link.Name)
		switch {
		case c.Free:
			elsewhere := s.new(e.Group.Name)
			person.links[e.Link.Name] = elsewhere
			s.add("%s.expect(409, %s)", call("me", s.ref(person), value), message())
			s.add("%s", linkIs(me, s.ref(person), e.Link.Name, s.ref(elsewhere)))
		default:
			held := c.Value
			if c.Param {
				held = value
			}
			if !same {
				w.cannot(key("check", i), "another check refuses them first")
				continue
			}
			person.links[e.Link.Name] = group
			person.fields[column] = strconv.Quote(held)
			s.add("%s.expect(409, %s)", call("me", s.ref(person), held), message())
			s.add("%s", holds(s, person, held))
			test = "Already" + exported(held)
		}
		w.test(s, name+"_"+test, "The check refuses, and nothing changes.", true, key("check", i))
	}

	s, _, person = arrange(all, nil)
	s.add("%s.expect(401)", call("nil", s.ref(person), value))
	w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))

	s, _, _ = arrange(all, nil)
	s.add("a.call(me, \"POST\", %q, row{}).expect(400)", path)
	w.test(s, name+"_NothingSent", "Every value is needed.", true, key("required"))

	if e.Param && e.Field.Type == "enums" {
		s, _, person = arrange(all, nil)
		s.add("%s.expect(400)", call("me", s.ref(person), "no-such-value"))
		w.test(s, name+"_BadValue", "This value is refused.", true, key("bad"))
	}
	s, _, _ = arrange(all, nil)
	s.add("%s.expect(422)", call("me", "999999", value))
	w.test(s, name+"_Unknown"+exported(me.Name), "There is no such record.", true, key("unknown"))
}
