package generate

import (
	"fmt"
	"strconv"
	"strings"

	"vof/internal/model"
)

// pairCase is one arranged request of a link scenario.
type pairCase struct {
	s             *scene
	group, member *obj
	sent          string // the value sent, unquoted
}

// call is the request.
func (c *pairCase) call(p *model.Pairing, who string) string {
	body := map[string]string{lower(p.Member.Name + "-id"): c.s.ref(c.member)}
	if p.Param {
		body[lower("new-"+p.Field.Name)] = strconv.Quote(c.sent)
	}
	return fmt.Sprintf("a.call(%s, \"POST\", fmt.Sprintf(%q, %s), %s)", who,
		"/"+p.Group.Plural+"/%d/"+p.Member.Plural, c.s.ref(c.group), literal(body))
}

// count checks how many rows pair the two, optionally with a value.
func (c *pairCase) count(m *model.Model, p *model.Pairing, n int, value string) string {
	table, _, _ := pairTable(m, p.Pair)
	query := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s_id = $1 AND %s_id = $2",
		table, snake(p.Group.Name), snake(p.Member.Name))
	args := []string{c.s.ref(c.group), c.s.ref(c.member)}
	if value != "" {
		query += fmt.Sprintf(" AND %s::text = $3", ident(p.Field.Name))
		args = append(args, strconv.Quote(value))
	}
	return fmt.Sprintf("a.expectCount(%d, %q, %s)", n, query, strings.Join(args, ", "))
}

// pairOf is a membership of the member being added.
func pairOf(p *model.Pairing, value string) *model.Membership {
	return &model.Membership{Pair: p.Pair, Group: p.Group.Name, Field: p.Field.Name, Value: value}
}

// values lists what a test may send, the least usual first.
func sendable(p *model.Pairing) []string {
	if p.Field == nil {
		return []string{""}
	}
	if !p.Param {
		return []string{p.Value}
	}
	if p.Field.Type == "text" {
		return []string{"new", "old"}
	}
	var out, usual []string
	for _, v := range p.Field.Values {
		if p.Field.Default != nil && *p.Field.Default == v {
			usual = append(usual, v)
			continue
		}
		out = append(out, v)
	}
	return append(out, usual...)
}

// pairArrange sets up the checks before "stop" to pass.
// A negative stop passes every check.
func (w *writer) pairArrange(p *model.Pairing, stop int, choose map[*model.Check]int) (*pairCase, bool) {
	s := w.scene()
	c := &pairCase{s: s, group: s.new(p.Group.Name), sent: sendable(p)[0]}
	c.member = s.new(p.Member.Name)
	for check, side := range choose {
		s.choose[check] = side
	}
	for i, check := range p.Checks {
		if stop >= 0 && i >= stop {
			break
		}
		switch {
		case check.Caller != nil:
			s.meetAs(check.Caller, c.group, true)
		case check.Mine != nil:
			team := c.group.links[check.Theirs.Name]
			if team == nil {
				team = s.new(check.Theirs.Target)
			}
			if !set(c.group, check.Theirs.Name, team) || !set(c.member, check.Mine.Name, team) {
				return nil, false
			}
		}
	}
	return c, true
}

func (w *writer) pairing(p *model.Pairing) {
	n, name := p.Name, exported(p.Name)
	key := func(parts ...any) string { return id(append([]any{"pair", n}, parts...)...) }
	sent := sendable(p)

	if c, ok := w.pairArrange(p, -1, nil); ok {
		c.s.add("%s.expect(204)", c.call(p, "me"))
		c.s.add("%s", c.count(w.m, p, 1, c.sent))
		w.test(c.s, name+"_Works", "The two are paired.", true, key("works"))
	}
	// A pair already there takes the new value.
	if len(sent) > 1 {
		if c, ok := w.pairArrange(p, -1, nil); ok {
			c.s.pair(pairOf(p, sent[1]), c.group, c.member)
			c.s.add("%s.expect(204)", c.call(p, "me"))
			c.s.add("%s", c.count(w.m, p, 1, c.sent))
			c.s.add("%s", c.count(w.m, p, 1, ""))
			w.test(c.s, name+"_Changes", "A pair already there is changed.", true, key("changes"))
		}
	}

	for i, check := range p.Checks {
		if check.Caller != nil {
			for j := range check.Caller.Or {
				c, ok := w.pairArrange(p, -1, map[*model.Check]int{check.Caller: j + 1})
				if !ok {
					w.cannot(key("or", i, j+1), "no setup reaches it")
					continue
				}
				c.s.add("%s.expect(204)", c.call(p, "me"))
				w.test(c.s, name+"_"+optionName(check.Caller.Any()[j+1]), "This way of passing works too.", true, key("or", i, j+1))
			}
			w.outsiders(check.Caller, name, key, i, func() (*scene, *obj, string, bool) {
				c, ok := w.pairArrange(p, i, nil)
				if !ok {
					return nil, nil, "", false
				}
				return c.s, c.group, c.call(p, "me"), true
			})
			continue
		}
		c, ok := w.pairArrange(p, i, nil)
		if !ok {
			w.cannot(key("check", i), "it cannot fail on its own")
			continue
		}
		var test string
		already := 0
		if check.Mine != nil {
			team := c.group.links[check.Theirs.Name]
			if team == nil {
				team = c.s.new(check.Theirs.Target)
			}
			if !set(c.group, check.Theirs.Name, team) || !set(c.member, check.Mine.Name, c.s.new(check.Theirs.Target)) {
				w.cannot(key("check", i), "it cannot fail on its own")
				continue
			}
			test = "Other" + exported(check.Theirs.Name)
		} else {
			value := check.Value
			if check.Param {
				value = c.sent
			}
			if value == "" && p.Field != nil {
				value = sent[0]
			}
			c.s.pair(pairOf(p, value), c.group, c.member)
			test, already = "Already"+exported(value), 1
		}
		var message []string
		for _, part := range check.Message {
			if part.Param != "" {
				message = append(message, c.sent)
				continue
			}
			message = append(message, part.Text)
		}
		c.s.add("%s.expect(409, %s)", c.call(p, "me"), exact(strings.Join(message, "")))
		c.s.add("%s", c.count(w.m, p, already, ""))
		w.test(c.s, name+"_"+test, "The check refuses, and nothing changes.", true, key("check", i))
	}

	plain := func() *pairCase {
		c, _ := w.pairArrange(p, -1, nil)
		return c
	}
	if c := plain(); c != nil {
		c.s.add("%s.expect(401)", c.call(p, "nil"))
		w.test(c.s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
	}
	if c := plain(); c != nil {
		c.s.add("a.call(me, \"POST\", fmt.Sprintf(%q, %s), row{}).expect(400)",
			"/"+p.Group.Plural+"/%d/"+p.Member.Plural, c.s.ref(c.group))
		w.test(c.s, name+"_NothingSent", "Every value is needed.", true, key("required"))
	}
	if p.Param && p.Field.Type == "enums" {
		if c := plain(); c != nil {
			c.sent = "no-such-value"
			c.s.add("%s.expect(400)", c.call(p, "me"))
			w.test(c.s, name+"_BadValue", "This value is refused.", true, key("bad"))
		}
	}
	// An unknown member is only reported to someone allowed to ask.
	if c := plain(); c != nil {
		call := fmt.Sprintf("a.call(me, \"POST\", fmt.Sprintf(%q, %s), %s)", "/"+p.Group.Plural+"/%d/"+p.Member.Plural,
			c.s.ref(c.group), pairBody(p, "999999", c.sent))
		c.s.add("%s.expect(422)", call)
		w.test(c.s, name+"_Unknown"+exported(p.Member.Name), "There is no such record.", true, key("unknown"))
	}
}

func pairBody(p *model.Pairing, member, sent string) string {
	body := map[string]string{lower(p.Member.Name + "-id"): member}
	if p.Param {
		body[lower("new-"+p.Field.Name)] = strconv.Quote(sent)
	}
	return literal(body)
}
