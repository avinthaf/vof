package generate

import (
	"fmt"
	"slices"
	"strconv"

	"vof/internal/model"
)

// otherThan is a value of the field that the rule doesn't count.
func otherThan(k *model.Keep) string {
	if i := slices.IndexFunc(k.Field.Values, func(v string) bool { return v != k.Value }); i >= 0 {
		return k.Field.Values[i]
	}
	return "x"
}

// keeps tests a rule in the database, then through each request it can stop.
func (w *writer) keeps(k *model.Keep) {
	name := exported(keepName(k))
	key := func(parts ...any) string { return id(append([]any{"keeps", keepName(k)}, parts...)...) }
	table, column := ident(k.Member.Plural), ident(k.Field.Name)
	link, other := snake(k.Link.Name)+"_id", otherThan(k)

	s := w.scene()
	group := s.new(k.Group.Name)
	member := func(value string) *obj {
		o := s.new(k.Member.Name)
		o.links[k.Link.Name] = group
		o.fields[column] = strconv.Quote(value)
		return o
	}
	last, second := member(k.Value), member(other)
	change := fmt.Sprintf("UPDATE %s SET %s = $2 WHERE id = $1", table, column)
	expect := func(message, query, who, value string) {
		s.add("a.expectRule(%q, %q, %s%s)", message, query, who, value)
	}
	expect(k.Message, change, s.ref(last), ", "+strconv.Quote(other))
	if k.Link.Optional {
		expect(k.Message, fmt.Sprintf("UPDATE %s SET %s = NULL WHERE id = $1", table, link), s.ref(last), "")
	}
	expect(k.Message, fmt.Sprintf("DELETE FROM %s WHERE id = $1", table), s.ref(last), "")
	// With a second holder, the first may go.
	expect("", change, s.ref(second), ", "+strconv.Quote(k.Value))
	expect("", change, s.ref(last), ", "+strconv.Quote(other))
	w.test(s, name+"_Kept", "The last one cannot be lost.", false, key())

	for _, e := range w.m.Enrolments {
		w.keptFrom(k, e, name, key)
	}
}

// keptFrom tests the rule through a request that changes a teammate.
func (w *writer) keptFrom(k *model.Keep, e *model.Enrolment, name string, key func(...any) string) {
	if !enrolCanLose(w.m, k, e) {
		return
	}
	column := ident(k.Field.Name)
	sent := otherThan(k)
	if !e.Param {
		sent = e.Value
	}
	body := map[string]string{lower(w.m.SignIn.Name + "-id"): "me.id"}
	if e.Param {
		body[lower("new-"+e.Sent)] = strconv.Quote(sent)
	}
	call := fmt.Sprintf("a.call(me, \"POST\", %q, %s)", "/"+e.Link.Name+"/"+w.m.SignIn.Plural, literal(body))

	arrange := func() (*scene, *obj) {
		s := w.scene()
		group := s.new(e.Group.Name)
		s.me.links[e.Link.Name] = group
		for _, c := range e.Checks {
			if c.Caller != nil {
				s.meet(c.Caller, nil, nil, true)
			}
		}
		s.me.fields[column] = strconv.Quote(k.Value)
		return s, group
	}
	s, _ := arrange()
	s.add("%s.expect(409, %s)", call, exact(k.Message))
	s.add("%s", columnIs(w.m.SignIn, "me.id", k.Field, strconv.Quote(k.Value)))
	w.test(s, name+"_"+exported(e.Name)+"Refused", "The last one cannot step down.", true, key(e.Name))

	s, group := arrange()
	mate := s.new(w.m.SignIn.Name)
	mate.links[e.Link.Name] = group
	mate.fields[column] = strconv.Quote(k.Value)
	s.add("%s.expect(204)", call)
	w.test(s, name+"_"+exported(e.Name)+"Spare", "With a second, one may step down.", true, key(e.Name, "spare"))
}

// enrolCanLose reports whether a request could take the value from the last one.
func enrolCanLose(m *model.Model, k *model.Keep, e *model.Enrolment) bool {
	return k.Member == m.SignIn && k.Link.Name == e.Link.Name && k.Field.Name == e.Field.Name &&
		(e.Param || e.Value != k.Value) &&
		slices.ContainsFunc(e.Checks, func(c *model.EnrolCheck) bool { return c.Same })
}
