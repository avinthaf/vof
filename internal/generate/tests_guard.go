package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// linked is the set-up shared by the tests of one kind's links to itself.
type linked struct {
	w *writer
	e *model.Entity
	p *model.ManyToMany // nil without pairs
	s *scene
	// here holds the records that every linked record must share.
	here map[string]*obj
}

func (w *writer) linked(e *model.Entity) *linked {
	l := &linked{w: w, e: e, p: w.m.SelfPairs(e), s: w.scene(), here: map[string]*obj{}}
	for _, g := range w.m.Guards {
		if g.Entity == e && g.Same != nil {
			l.here[g.Same.Name] = l.s.new(g.Same.Target)
		}
	}
	return l
}

// record adds one that may link to the others.
func (l *linked) record() *obj {
	o := l.s.new(l.e.Name)
	for name, shared := range l.here {
		o.links[name] = shared
	}
	return o
}

// expect runs a change that the database must refuse, or must allow.
func (l *linked) expect(message, query string, args ...string) {
	l.s.add("a.expectRule(%q, %q, %s)", message, query, strings.Join(args, ", "))
}

// set points a one-valued link at a record.
func (l *linked) set(message string, r model.Reference, from, to *obj) {
	l.expect(message, fmt.Sprintf("UPDATE %s SET %s_id = $2 WHERE id = $1", ident(l.e.Plural), snake(r.Name)),
		l.s.ref(from), l.s.ref(to))
}

// join pairs two records. Chosen overrides a value the pair would need.
func (l *linked) join(message string, from, to *obj, chosen map[string]string) {
	table, one, other := selfTable(l.e)
	values := pairValues(*l.p)
	for column, value := range chosen {
		values[column] = strconv.Quote(value)
	}
	columns, marks, args := []string{one, other}, []string{"$1", "$2"}, []string{l.s.ref(from), l.s.ref(to)}
	for _, f := range l.p.Fields {
		if value, ok := values[ident(f.Name)]; ok {
			columns, args = append(columns, ident(f.Name)), append(args, value)
			marks = append(marks, fmt.Sprintf("$%d", len(args)))
		}
	}
	l.expect(message, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table,
		strings.Join(columns, ", "), strings.Join(marks, ", ")), args...)
}

// valueOf picks a value of the field that passes, or false when there is none.
func valueOf(f parser.Field, ok func(string) bool) (string, bool) {
	if i := slices.IndexFunc(f.Values, ok); i >= 0 {
		return f.Values[i], true
	}
	return "", false
}

// looped reports whether a rule stops this value from looping.
func looped(m *model.Model, e *model.Entity, field, value string) bool {
	return slices.ContainsFunc(m.Guards, func(g *model.Guard) bool {
		return g.Entity == e && g.Pair != nil && g.Field == field && g.Value == value
	})
}

// links tests everything about records linking to their own kind.
func (w *writer) links(e *model.Entity) {
	self, p := model.SelfLinks(e), w.m.SelfPairs(e)
	name := exported(e.Name)
	key := func(parts ...any) string { return id(append([]any{"links", e.Name}, parts...)...) }

	for _, r := range self {
		l := w.linked(e)
		one := l.record()
		l.expect(selfRefusal(e), fmt.Sprintf("UPDATE %s SET %s_id = id WHERE id = $1", ident(e.Plural), snake(r.Name)),
			l.s.ref(one))
		w.test(l.s, name+exported(r.Name)+"_Self", "A record cannot link to itself.", false, key(r.Name, "self"))

		if e.LogsName(r.Name) {
			l := w.linked(e)
			one, two := l.record(), l.record()
			l.set("", r, one, two)
			l.s.add("a.expectCount(1, %q, %s)", fmt.Sprintf("SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND field = %s",
				snake(e.Name), snake(e.Name), quoteSQL(r.Name)), l.s.ref(one))
			w.test(l.s, name+exported(r.Name)+"_Logged", "The change is kept.", false, key(r.Name, "log"))
		}
	}
	if p != nil {
		l := w.linked(e)
		one := l.record()
		l.join(selfRefusal(e), one, one, nil)
		w.test(l.s, name+"Pairs_Self", "A record cannot link to itself.", false, key("pairs", "self"))
	}

	for _, g := range w.m.Guards {
		if g.Entity != e {
			continue
		}
		switch {
		case g.Link != nil:
			l := w.linked(e)
			one, two, three := l.record(), l.record(), l.record()
			l.set("", *g.Link, two, one)
			l.set("", *g.Link, three, two)
			l.set(g.Message, *g.Link, one, three)
			w.test(l.s, exported(loopName(g)), "No loop can be made.", false, key("loop", loopName(g)))
		case g.Pair != nil:
			l := w.linked(e)
			one, two, three := l.record(), l.record(), l.record()
			column := ident(g.Field)
			value := map[string]string{column: g.Value}
			l.join("", one, two, value)
			l.join("", two, three, value)
			l.join(g.Message, three, one, value)
			// Another value may close the circle.
			field := g.Pair.Fields[slices.IndexFunc(g.Pair.Fields, func(f parser.Field) bool { return f.Name == g.Field })]
			if free, ok := valueOf(field, func(v string) bool { return !looped(w.m, e, g.Field, v) }); ok {
				l.join("", three, one, map[string]string{column: free})
			}
			w.test(l.s, exported(loopName(g)), "No loop can be made.", false, key("loop", loopName(g)))
		default:
			w.sameRule(e, g, key)
		}
	}
	if p == nil {
		return
	}

	for _, f := range p.Fields {
		both, ok := valueOf(f, func(v string) bool { return slices.Contains(f.BothWays, v) })
		if ok {
			l := w.linked(e)
			one, two := l.record(), l.record()
			column := ident(f.Name)
			l.join("", one, two, map[string]string{column: both})
			l.join(twiceRefusal(e), two, one, map[string]string{column: both})
			if oneWay, ok := valueOf(f, func(v string) bool { return !slices.Contains(f.BothWays, v) }); ok {
				l.join(twiceRefusal(e), two, one, map[string]string{column: oneWay})
			}
			w.test(l.s, name+exported(f.Name)+"_Twice", "A link that works both ways is kept once.", false,
				key("twice", f.Name))
		}
		// One-way values may point back, unless a rule says no loops.
		free, ok := valueOf(f, func(v string) bool {
			return !slices.Contains(f.BothWays, v) && !looped(w.m, e, f.Name, v)
		})
		if ok {
			l := w.linked(e)
			one, two := l.record(), l.record()
			value := map[string]string{ident(f.Name): free}
			l.join("", one, two, value)
			l.join("", two, one, value)
			w.test(l.s, name+exported(f.Name)+"_BackAgain", "A one-way link may be returned.", false,
				key("back", f.Name))
		}
	}

	for _, logged := range e.Log {
		if logged.Pair != nil {
			w.pairHistoryTest(e, *logged.Field, key)
		}
	}
}

// sameRule tests that linked records share a link, however they are linked.
func (w *writer) sameRule(e *model.Entity, g *model.Guard, key func(...any) string) {
	move := fmt.Sprintf("UPDATE %s SET %s_id = $2 WHERE id = $1", ident(e.Plural), snake(g.Same.Name))
	arrange := func() (l *linked, one, near, far *obj, there *obj) {
		l = w.linked(e)
		there = l.s.new(g.Same.Target)
		one, near, far = l.record(), l.record(), l.record()
		far.links[g.Same.Name] = there
		return
	}
	name := exported(e.Name + "-same-" + g.Same.Name)
	for _, r := range model.SelfLinks(e) {
		l, one, near, far, there := arrange()
		l.set(g.Message, r, one, far)
		l.set("", r, one, near)
		l.expect(g.Message, move, l.s.ref(near), l.s.ref(there))
		l.expect(g.Message, move, l.s.ref(one), l.s.ref(there))
		w.test(l.s, name+exported(r.Name), "Linked records stay alike.", false, key("same", g.Same.Name, r.Name))
	}
	if w.m.SelfPairs(e) != nil {
		l, one, near, far, there := arrange()
		l.join(g.Message, one, far, nil)
		l.join("", one, near, nil)
		l.expect(g.Message, move, l.s.ref(near), l.s.ref(there))
		l.expect(g.Message, move, l.s.ref(one), l.s.ref(there))
		w.test(l.s, name+"Pairs", "Paired records stay alike.", false, key("same", g.Same.Name, "pairs"))
	}
}

// pairHistoryTest checks that both records keep each change to their link.
func (w *writer) pairHistoryTest(e *model.Entity, f parser.Field, key func(...any) string) {
	l := w.linked(e)
	one, two := l.record(), l.record()
	table, mine, theirs := selfTable(e)
	column := ident(f.Name)
	first, _ := sample(f)
	if len(f.Values) > 0 {
		first = strconv.Quote(f.Values[0])
	}
	value, _ := strconv.Unquote(first)
	far := "incoming " + f.Name
	if slices.Contains(f.BothWays, value) {
		far = f.Name
	}
	kept := fmt.Sprintf("SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND field = $2", snake(e.Name), snake(e.Name))
	count := func(want int, who *obj, field, where string, args ...string) {
		all := append([]string{l.s.ref(who), strconv.Quote(field)}, args...)
		l.s.add("a.expectCount(%d, %q, %s)", want, kept+where, strings.Join(all, ", "))
	}
	named := ""
	if label := w.m.Label(e); label != "" {
		named = fmt.Sprintf(" AND to_name = (SELECT %s::text FROM %s WHERE id = $4)", ident(label), ident(e.Plural))
	}
	added := func(who, them *obj, field string) {
		args := []string{first}
		if named != "" {
			args = append(args, l.s.ref(them))
		}
		count(1, who, field, " AND from_value IS NULL AND to_value = $3"+named, args...)
	}

	l.join("", one, two, map[string]string{column: value})
	added(one, two, f.Name)
	added(two, one, far)

	pair := fmt.Sprintf(" WHERE %s = $1 AND %s = $2", mine, theirs)
	now, nowFar := value, far
	if next, ok := valueOf(f, func(v string) bool { return v != value }); ok {
		l.expect("", fmt.Sprintf("UPDATE %s SET %s = $3%s", table, column, pair),
			l.s.ref(one), l.s.ref(two), strconv.Quote(next))
		now, nowFar = next, "incoming "+f.Name
		if slices.Contains(f.BothWays, next) {
			nowFar = f.Name
		}
		for _, side := range []struct {
			who   *obj
			field string
		}{{one, f.Name}, {two, nowFar}} {
			count(1, side.who, side.field, " AND from_value = $3 AND to_value = $4", first, strconv.Quote(next))
		}
	}
	gone := " AND from_value = $3 AND to_value IS NULL"
	l.expect("", "DELETE FROM "+table+pair, l.s.ref(one), l.s.ref(two))
	count(1, one, f.Name, gone, strconv.Quote(now))
	count(1, two, nowFar, gone, strconv.Quote(now))

	// Deleting one record still tells the other.
	l.join("", one, two, map[string]string{column: value})
	l.expect("", fmt.Sprintf("DELETE FROM %s WHERE id = $1", ident(e.Plural)), l.s.ref(one))
	l.s.add("a.expectCount(1, %q, %s, %s, %s)", kept+" AND from_value = $3 AND to_value IS NULL"+
		" AND created_at = (SELECT max(created_at) FROM "+snake(e.Name)+"_logs)",
		l.s.ref(two), strconv.Quote(far), first)
	w.test(l.s, exported(e.Name)+exported(f.Name)+"_History", "Both records keep the history of a link.", false,
		key("history", f.Name))
}

// links lists what a kind's links to itself promise.
func (l *ledger) links(m *model.Model) {
	for _, e := range m.Entities {
		self, p := model.SelfLinks(e), m.SelfPairs(e)
		where := at(e.Path, 1)
		key := func(parts ...any) string { return id(append([]any{"links", e.Name}, parts...)...) }
		for _, r := range self {
			l.need(key(r.Name, "self"), at(e.Path, r.Line), "%s cannot be its own %s", words(e.Name), r.Name)
			if e.LogsName(r.Name) {
				l.need(key(r.Name, "log"), at(e.Path, e.UpdatesLine), "changes to %s are logged", r.Name)
			}
		}
		if p != nil {
			l.need(key("pairs", "self"), where, "%s cannot be paired with itself", words(e.Name))
			for _, f := range p.Fields {
				if len(f.BothWays) > 0 {
					l.need(key("twice", f.Name), at(p.Path, f.Line), "a %s that works both ways is kept once", f.Name)
				}
				if _, ok := valueOf(f, func(v string) bool {
					return !slices.Contains(f.BothWays, v) && !looped(m, e, f.Name, v)
				}); ok {
					l.need(key("back", f.Name), at(p.Path, f.Line), "a one-way %s may be returned", f.Name)
				}
			}
		}
		for _, g := range m.Guards {
			if g.Entity != e {
				continue
			}
			here := at(g.Path, g.Line)
			if g.Same == nil {
				l.need(key("loop", loopName(g)), here, "%s refuses a loop", g.Name)
				continue
			}
			for _, r := range self {
				l.need(key("same", g.Same.Name, r.Name), here, "%s holds for %s", g.Name, r.Name)
			}
			if p != nil {
				l.need(key("same", g.Same.Name, "pairs"), here, "%s holds for pairs", g.Name)
			}
		}
		for _, logged := range e.Log {
			if logged.Pair != nil {
				l.need(key("history", logged.Name), at(e.Path, e.UpdatesLine), "changes to %s are logged", logged.Name)
			}
		}
	}
}
