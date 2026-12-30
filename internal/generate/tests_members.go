package generate

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// paired is one row a test puts in a many-to-many table.
type paired struct {
	link   model.ManyToMany
	a, b   *obj // in the order of link.A and link.B
	values map[string]string
}

// pair puts the group and the member together. It does so once.
// A wanted value replaces the default.
func (s *scene) pair(m *model.Membership, group, member *obj) *paired {
	a, b := group, member
	if m.Group != m.Pair.A {
		a, b = member, group
	}
	p := s.paired(a, b)
	if p == nil {
		p = &paired{link: m.Pair, a: a, b: b, values: pairValues(m.Pair)}
		s.pairs = append(s.pairs, p)
	}
	if m.Value != "" {
		p.values[ident(m.Field)] = strconv.Quote(m.Value)
	}
	return p
}

func (s *scene) paired(a, b *obj) *paired {
	i := slices.IndexFunc(s.pairs, func(p *paired) bool { return p.a == a && p.b == b })
	if i < 0 {
		return nil
	}
	return s.pairs[i]
}

// pairValues fills the values a pair cannot do without.
func pairValues(link model.ManyToMany) map[string]string {
	out := map[string]string{}
	for _, f := range link.Fields {
		if !f.Optional && f.Default == nil {
			out[ident(f.Name)], _ = sample(f)
		}
	}
	return out
}

// otherValue is a value of the field that the check does not accept.
func otherValue(m *model.Membership) (string, bool) {
	if m.Value == "" {
		return "", false
	}
	for _, f := range m.Pair.Fields {
		if f.Name != m.Field {
			continue
		}
		if f.Type == "text" {
			return strconv.Quote("x" + m.Value[:len(m.Value)-1]), true
		}
		for _, v := range f.Values {
			if v != m.Value {
				return strconv.Quote(v), true
			}
		}
	}
	return "", false
}

// pairRow is the arguments that name one pair's table and values.
func (s *scene) pairRow(p *paired) string {
	table, a, b := pairTable(s.w.m, p.link)
	values := map[string]string{snake(a.Name) + "_id": s.ref(p.a), snake(b.Name) + "_id": s.ref(p.b)}
	maps.Copy(values, p.values)
	return fmt.Sprintf("%q, %s", table, literal(values))
}

// pairIs checks for the row a request should have made.
func pairIs(m *model.Model, e *model.Entity, j model.Join, record, me string) string {
	table, _, _ := pairTable(m, j.Pair)
	other := j.Pair.A
	if other == e.Name {
		other = j.Pair.B
	}
	where := fmt.Sprintf("%s_id = $1 AND %s_id = $2", snake(e.Name), snake(other))
	args := []string{record, me}
	want := func(column, value string) {
		args = append(args, strconv.Quote(value))
		where += fmt.Sprintf(" AND %s::text = $%d", column, len(args))
	}
	for _, f := range j.Pair.Fields {
		i := slices.IndexFunc(j.With, func(x parser.Set) bool { return x.Field == f.Name })
		switch {
		case i >= 0:
			want(ident(f.Name), j.With[i].Value)
		case f.Default != nil && f.Type != "datetime":
			want(ident(f.Name), *f.Default)
		}
	}
	return fmt.Sprintf("a.expectCount(1, %q, %s)", "SELECT count(*) FROM "+table+" WHERE "+where, strings.Join(args, ", "))
}

// outsiders writes the refusals of one membership check.
// The "arrange" function sets up everything but the pair, and returns the group.
func (w *writer) outsiders(c *model.Check, name string, key func(...any) string, i int,
	arrange func() (*scene, *obj, string, bool)) {
	group := exported(c.Member.Group)
	try := func(test, comment, wrong, proof string) {
		s, record, call, ok := arrange()
		if !ok {
			w.cannot(proof, "it cannot fail on its own")
			return
		}
		if wrong != "" {
			s.pair(c.Member, record, s.me).values[ident(c.Member.Field)] = wrong
		}
		s.add("%s.%s", call, w.refused(s, c, "403"))
		w.test(s, name+"_"+test, comment, true, proof)
	}
	try("NotIn"+group, "A caller who is not in it is refused.", "", key("check", i))
	if wrong, ok := otherValue(c.Member); ok {
		try("Not"+exported(c.Member.Value)+"Of"+group, "Being in it is not enough.", wrong, key("wrong", i))
	}
}
