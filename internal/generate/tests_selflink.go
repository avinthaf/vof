package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// linking is one request that can pair its record with another.
type linking struct {
	e *model.Entity
	j *model.SelfJoin
	// start sets up a caller who may send the request.
	start func() (s *scene, record *obj, body map[string]string)
	// send writes the request for a body. "id" names the record afterwards.
	send func(s *scene, record *obj, body map[string]string) string
}

// another adds a record that may be linked to this one.
func (w *writer) another(s *scene, record *obj, j *model.SelfJoin) *obj {
	other := s.new(record.entity.Name)
	for _, g := range w.m.Guards {
		if g.Same == nil || g.Entity != record.entity {
			continue
		}
		shared := record.links[g.Same.Name]
		if shared == nil {
			shared = s.new(g.Same.Target)
			record.links[g.Same.Name] = shared
		}
		other.links[g.Same.Name] = shared
	}
	return other
}

// linkValues are what the caller sends for each "new-" value.
func linkValues(j *model.SelfJoin) map[string]string {
	out := map[string]string{}
	for _, s := range j.Sets {
		if !s.Param {
			continue
		}
		f := setField(j, s)
		value, _ := sample(f)
		if len(f.Values) > 0 {
			value = strconv.Quote(f.Values[0])
		}
		out[paramKey(f.Name)] = value
	}
	return out
}

// pairCount counts the rows from one record to another that hold these values.
func pairCount(e *model.Entity, j *model.SelfJoin, want int, record, other string, body map[string]string) string {
	table, one, two := selfTable(e)
	query := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = $1 AND %s = $2", table, one, two)
	ends := []string{record, other}
	if j.Reverse {
		ends = []string{other, record}
	}
	for _, s := range j.Sets {
		value := strconv.Quote(s.Value)
		if s.Param {
			if body == nil {
				continue
			}
			value = body[paramKey(s.Field)]
		}
		ends = append(ends, value)
		query += fmt.Sprintf(" AND %s = $%d", ident(s.Field), len(ends))
	}
	return fmt.Sprintf("a.expectCount(%d, %q, %s)", want, query, strings.Join(ends, ", "))
}

// selfLinked tests a request's "link ... to other ..." line.
func (w *writer) selfLinked(name string, signIn bool, key func(...any) string, one linking) {
	e, j := one.e, one.j
	other := otherKey(e)
	// run sends the other record and its values, changed as asked.
	run := func(test, comment, proof string, change func(*scene, *obj, map[string]string) []string) {
		s, record, body := one.start()
		target := w.another(s, record, j)
		body[other] = s.ref(target)
		for k, v := range linkValues(j) {
			body[k] = v
		}
		lines := change(s, target, body)
		call := one.send(s, record, body)
		if len(lines) == 0 {
			return
		}
		s.add("%s.%s", call, lines[0])
		s.body = append(s.body, lines[1:]...)
		w.test(s, name+"_"+test, comment, signIn, proof)
	}

	// The record's own ID is only known after it is made.
	s, record, body := one.start()
	target := w.another(s, record, j)
	body[other] = s.ref(target)
	for k, v := range linkValues(j) {
		body[k] = v
	}
	call := one.send(s, record, body)
	made, id := record.name == "", ""
	if made {
		s.add("made := %s.expect(201)", call)
		id = "made.id()"
	} else {
		s.add("%s.expect(200)", call)
		id = s.ref(record)
	}
	s.add("%s", pairCount(e, j, 1, id, s.ref(target), body))
	w.test(s, name+"_LinksOther", "The two records are paired.", signIn, key("self"))

	run("UnknownOther", "The other record does not exist.", key("self-unknown"),
		func(s *scene, _ *obj, body map[string]string) []string {
			body[other] = "999999"
			return []string{"expect(422)"}
		})
	for _, set := range j.Sets {
		if !set.Param {
			continue
		}
		f := setField(j, set)
		sent := paramKey(f.Name)
		if f.Default == nil && !f.Optional {
			run("LinkWithout"+exported(f.Name), "A value the pair needs is left out.", key("self-half", f.Name),
				func(_ *scene, _ *obj, body map[string]string) []string {
					delete(body, sent)
					return []string{"expect(400)"}
				})
		}
		if j.Optional {
			run(exported(f.Name)+"WithoutOther", "A value is sent with no record to link.", key("self-lonely", f.Name),
				func(_ *scene, _ *obj, body map[string]string) []string {
					delete(body, other)
					return []string{"expect(400)"}
				})
		}
		if f.Type == "enums" {
			run("Link"+exported(f.Name)+"OneOf", "This value is refused.", key("self-value", f.Name),
				func(_ *scene, _ *obj, body map[string]string) []string {
					body[sent] = `"nope"`
					return []string{"expect(400)"}
				})
		}
		if record.name != "" {
			w.selfChanges(name, signIn, key, one, f)
		}
	}
	if i := slices.IndexFunc(w.m.Guards, func(g *model.Guard) bool { return g.Entity == e && g.Same != nil }); i >= 0 {
		run("LinkUnlike", "Records that differ cannot be linked.", key("self-unlike"),
			func(s *scene, target *obj, _ map[string]string) []string {
				delete(target.links, w.m.Guards[i].Same.Name)
				return []string{"expect(409, " + exact(w.m.Guards[i].Message) + ")"}
			})
	}

	// A record already saved can be paired by hand first.
	if record.name == "" {
		return
	}
	s, record, body = one.start()
	for k, v := range linkValues(j) {
		body[k] = v
	}
	body[other] = s.ref(record)
	s.add("%s.expect(409, %s)", one.send(s, record, body), exact(selfRefusal(e)))
	w.test(s, name+"_LinksItself", "A record cannot link to itself.", signIn, key("self-itself"))
}

// selfChanges tests what a second link between two saved records does.
func (w *writer) selfChanges(name string, signIn bool, key func(...any) string, one linking, f parser.Field) {
	e, j := one.e, one.j
	table, first, second := selfTable(e)
	column, sent, other := ident(f.Name), paramKey(f.Name), otherKey(e)
	oneWay := func(v string) bool { return !slices.Contains(f.BothWays, v) }
	both, hasBoth := valueOf(f, func(v string) bool { return !oneWay(v) })
	// before pairs the two by hand, then the request says something else.
	before := func(test, comment, proof string, reverse bool, had, now string, want []int) {
		s, record, body := one.start()
		target := w.another(s, record, j)
		for k, v := range linkValues(j) {
			body[k] = v
		}
		body[other], body[sent] = s.ref(target), strconv.Quote(now)
		ends := []*obj{record, target}
		if j.Reverse != reverse {
			ends = []*obj{target, record}
		}
		values := pairValues(j.Pair)
		values[column] = strconv.Quote(had)
		columns, marks, args := []string{first, second}, []string{"$1", "$2"}, []string{s.ref(ends[0]), s.ref(ends[1])}
		for _, x := range j.Pair.Fields {
			if v, ok := values[ident(x.Name)]; ok {
				columns, args = append(columns, ident(x.Name)), append(args, v)
				marks = append(marks, fmt.Sprintf("$%d", len(args)))
			}
		}
		s.add("a.expectRule(\"\", %q, %s)", fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table,
			strings.Join(columns, ", "), strings.Join(marks, ", ")), strings.Join(args, ", "))
		s.add("%s.expect(200)", one.send(s, record, body))
		forward := []string{s.ref(record), s.ref(target)}
		if j.Reverse {
			forward = []string{forward[1], forward[0]}
		}
		count := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = $1 AND %s = $2 AND %s = $3", table, first, second, column)
		s.add("a.expectCount(%d, %q, %s, %s, %s)", want[0], count, forward[0], forward[1], strconv.Quote(now))
		if reverse {
			s.add("a.expectCount(%d, %q, %s, %s, %s)", want[1], count, forward[1], forward[0], strconv.Quote(had))
		}
		w.test(s, name+"_"+test, comment, signIn, proof)
	}
	if next, ok := valueOf(f, func(v string) bool { return len(f.Values) > 0 && v != f.Values[0] }); ok {
		before("Changes"+exported(f.Name), "Linking again changes the value.", key("self-again", f.Name),
			false, f.Values[0], next, []int{1, 0})
	}
	if !hasBoth {
		return
	}
	// The same pair, said from the other end.
	before("KeptOnce", "A link that works both ways is not stored twice.", key("self-both", f.Name),
		true, both, both, []int{0, 1})
	if v, ok := valueOf(f, oneWay); ok {
		before("TurnsOneWay", "A one-way value replaces the shared one.", key("self-turn", f.Name),
			true, both, v, []int{1, 0})
		before("TurnsBothWays", "A shared value replaces the one-way one.", key("self-share", f.Name),
			true, v, both, []int{1, 0})
	}
}

// linkKeys lists what a request's link line promises.
func (l *ledger) linkKeys(m *model.Model, e *model.Entity, j *model.SelfJoin, n, where string, saved bool, key func(...any) string) {
	l.need(key("self"), where, "%s pairs the %s with another", n, words(e.Name))
	l.need(key("self-unknown"), where, "%s refuses an unknown %s", n, words(e.Name))
	for _, set := range j.Sets {
		if !set.Param {
			continue
		}
		f := setField(j, set)
		if f.Default == nil && !f.Optional {
			l.need(key("self-half", f.Name), where, "%s needs a %s with the other record", n, f.Name)
		}
		if j.Optional {
			l.need(key("self-lonely", f.Name), where, "%s refuses a %s with no other record", n, f.Name)
		}
		if f.Type == "enums" {
			l.need(key("self-value", f.Name), where, "%s refuses an unknown %s", n, f.Name)
		}
		if !saved {
			continue
		}
		if len(f.Values) > 1 {
			l.need(key("self-again", f.Name), where, "%s changes the %s of a pair", n, f.Name)
		}
		if len(f.BothWays) > 0 {
			l.need(key("self-both", f.Name), where, "%s keeps a pair once", n)
			if len(f.Values) > len(f.BothWays) {
				l.need(key("self-turn", f.Name), where, "%s turns a shared %s one-way", n, f.Name)
				l.need(key("self-share", f.Name), where, "%s turns a one-way %s shared", n, f.Name)
			}
		}
	}
	if slices.ContainsFunc(m.Guards, func(g *model.Guard) bool { return g.Entity == e && g.Same != nil }) {
		l.need(key("self-unlike"), where, "%s refuses to link unlike records", n)
	}
	if saved {
		l.need(key("self-itself"), where, "%s refuses to link a record to itself", n)
	}
}
