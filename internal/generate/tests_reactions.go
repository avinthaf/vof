package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// sends reports whether a create request can set a field or link.
func sends(c *model.Create, name string) bool {
	return slices.ContainsFunc(c.Fields, func(f model.Field) bool { return f.Name == name }) ||
		slices.ContainsFunc(c.References, func(l model.Link) bool { return l.Name == name })
}

// firing is one setup of a "when" file.
type firing struct {
	s       *scene
	record  *obj
	watched string            // the field or link being set
	value   *obj              // the new link, when watching a link
	text    string            // the new value's request expression, when watching a field
	stored  string            // the same value as stored
	sent    map[string]string // other values that came in the request
}

// holder is the record a source reads from, made if needed.
func (f *firing) holder(src model.Source) *obj {
	if !src.Through {
		return f.record
	}
	if src.Link.Name == f.watched {
		return f.value
	}
	if f.record.links[src.Link.Name] == nil {
		f.record.links[src.Link.Name] = f.s.new(src.Link.Target)
	}
	return f.record.links[src.Link.Name]
}

// compare makes the two sides the same, or different.
// It reports false when the setup cannot do that.
func (f *firing) compare(c model.Compare, same bool) bool {
	left, right := c.Left, c.Right
	if left.IsLink() {
		a, b := left.Link.Name, right.Link.Name
		if b == f.watched {
			a, b = b, a
		}
		if a == b {
			return same
		}
		if f.record.links[b] == nil {
			f.record.links[b] = f.s.new(left.Link.Target)
		}
		other := f.record.links[b]
		if a != f.watched {
			if same {
				return set(f.record, a, other)
			}
			if f.record.links[a] == nil {
				f.record.links[a] = f.s.new(left.Link.Target)
			}
			return f.record.links[a] != other
		}
		if same {
			f.value = other
		} else if f.value == nil || f.value == other {
			f.value = f.s.new(left.Link.Target)
		}
		return true
	}

	// Two fields. The watched one, if either, is already decided.
	mine := func(src model.Source) bool { return !src.Through && src.Field.Name == f.watched }
	if mine(right) {
		left, right = right, left
	}
	want := f.stored
	if !mine(left) {
		of := f.holder(left)
		if of == nil {
			return false
		}
		if want = of.fields[ident(left.Field.Name)]; want == "" {
			want, _ = plain(*left.Field, "left")
			of.fields[ident(left.Field.Name)] = want
		}
	}
	of := f.holder(right)
	if of == nil || mine(right) {
		return same && of != nil
	}
	if !same {
		want, _ = plain(*right.Field, "right")
		if right.Field.Type == "enums" && len(right.Field.Values) > 1 && want == f.stored {
			want = strconv.Quote(right.Field.Values[1])
		}
	}
	of.fields[ident(right.Field.Name)] = want
	return true
}

// plain is a database value, and the text a "when" file writes for it.
func plain(f parser.Field, of string) (stored, written string) {
	switch f.Type {
	case "email":
		text := strconv.Quote("of-" + of + "@example.com")
		return text, text
	case "number":
		if of == "right" {
			return "6", `"6"`
		}
		return "5", `"5"`
	case "decimal":
		if of == "right" {
			return `"6.5"`, `"6.5"`
		}
		return `"5.5"`, `"5.5"`
	case "enums":
		text := strconv.Quote(f.Values[0])
		return text, text
	}
	text := fmt.Sprintf("fit(%q, %d, %d)", f.Name+" of "+of, limit(f.AtLeast), limit(f.AtMost))
	return text, text
}

// written works out what a "when" file puts in one field of the new record.
func (f *firing) written(v model.Value) (string, bool) {
	parts := v.Parts
	if v.From != nil {
		parts = []model.Text{{Source: v.From}}
	}
	var pieces []string
	for _, part := range parts {
		src := part.Source
		if src == nil {
			pieces = append(pieces, strconv.Quote(part.Plain))
			continue
		}
		if src.IsLink() {
			return "", false
		}
		of := f.holder(*src)
		if of == nil {
			return "", false
		}
		if !src.Through {
			// The text reads the new value of the watched field.
			if src.Field.Name == f.watched {
				pieces = append(pieces, f.stored)
				continue
			}
			if text, ok := f.sent[src.Field.Name]; ok {
				pieces = append(pieces, text)
				continue
			}
		}
		stored := of.fields[ident(src.Field.Name)]
		if stored == "" {
			stored, _ = plain(*src.Field, of.name)
			of.fields[ident(src.Field.Name)] = stored
		}
		if src.Field.Type == "number" {
			stored = "fmt.Sprint(" + stored + ")"
		}
		pieces = append(pieces, stored)
	}
	return strings.Join(pieces, " + "), len(pieces) > 0
}

// wanted works out the query that finds the new record.
// It must run before the request line, as it may fill in records.
func (w *writer) wanted(f *firing, r *model.Reaction) (line string, proves []string) {
	var where, args []string
	match := func(column, kind, expression string) {
		args = append(args, "fmt.Sprint("+expression+")")
		where = append(where, fmt.Sprintf("%s = $%d::text::%s", column, len(args), kind))
	}
	for _, v := range r.Values {
		proof := id("when", r.Name, "value", v.Name())
		if v.Link != nil {
			var from *obj
			if v.From != nil && v.From.IsLink() {
				from = f.record.links[v.From.Link.Name]
				if v.From.Link.Name == f.watched {
					from = f.value
				}
			}
			if from == nil {
				w.cannot(proof, "the setup leaves it empty")
				continue
			}
			match(snake(v.Link.Name)+"_id", "bigint", f.s.ref(from))
		} else {
			text, ok := f.written(v)
			if !ok {
				w.cannot(proof, "its text cannot be worked out")
				continue
			}
			match(ident(v.Field.Name), sqlTypes[v.Field.Type], text)
		}
		proves = append(proves, proof)
		proves = append(proves, unusedKey(w, r.Create, v.Name())...)
	}
	query := count(r.Create)
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	return fmt.Sprintf("a.expectCount(1, %s)", strings.Join(append([]string{strconv.Quote(query)}, args...), ", ")), proves
}

// start picks the new value of the watched field.
func (f *firing) start(r *model.Reaction) {
	if !r.Watch.IsLink() {
		f.text, f.stored = sample(*r.Watch.Field)
	}
}

// settle makes every check hold, except the one at "broken".
func (f *firing) settle(r *model.Reaction, broken int) bool {
	for j, c := range r.Compares {
		if !f.compare(c, c.Not == (j == broken)) {
			return false
		}
	}
	if r.Watch.IsLink() && f.value == nil {
		f.value = f.s.new(r.Watch.Link.Target)
	}
	return true
}

// ruled gives the watched link's new record what the rules ask of it.
func (f *firing) ruled(r *model.Reaction) bool {
	for _, rule := range r.On.Rules {
		if r.Watch.IsLink() && rule.Link.Name == f.watched {
			if f.record.links[rule.Shared.Name] == nil {
				f.record.links[rule.Shared.Name] = f.s.new(rule.Shared.Target)
			}
			if rule.Member != nil {
				f.s.pair(rule.Member, f.record.links[rule.Shared.Name], f.value)
			} else if !set(f.value, rule.Theirs.Name, f.record.links[rule.Shared.Name]) {
				return false
			}
		}
	}
	return f.s.keep(f.record)
}

func (w *writer) reaction(r *model.Reaction) {
	// Two files watching one value would both add records.
	for _, other := range w.m.Reactions {
		if other != r && other.Create == r.Create && other.On == r.On && other.Watch.Name() == r.Watch.Name() {
			for _, o := range w.need.all {
				if strings.HasPrefix(o.id, "when/"+r.Name+"/") {
					w.cannot(o.id, "another \"when\" file watches the same value")
				}
			}
			return
		}
	}
	w.onCreate(r)
	w.onUpdate(r)
}

// onCreate tests a "when" file through the request that creates the record.
func (w *writer) onCreate(r *model.Reaction) {
	watched, name, n := r.Watch.Name(), exported(r.Name), r.Name
	i := slices.IndexFunc(w.m.Creates, func(c *model.Create) bool { return c.Entity == r.On && sends(c, watched) })
	if i < 0 {
		return
	}
	c := w.m.Creates[i]
	who := "nil"
	if c.NeedsSignIn() {
		who = "me"
	}

	// run writes one case. The check at "broken" fails, or none if -1.
	run := func(broken int) bool {
		s := w.scene()
		record, body, ok := w.arrange(s, c, -1)
		if !ok {
			return false
		}
		f := &firing{s: s, record: record, watched: watched, sent: map[string]string{}}
		f.start(r)
		// What the request sends is what the checks and text see.
		for _, x := range c.Fields {
			expression, ok := body[createKey(x)]
			if x.Name == watched {
				body[createKey(x)], expression, ok = f.text, f.stored, true
			}
			if !ok {
				continue
			}
			_, stored := sample(x.Field)
			if x.Name != watched {
				expression = stored
			}
			f.sent[x.Name] = expression
			record.fields[ident(x.Name)] = expression
		}
		before := map[string]*obj{}
		for k, v := range record.links {
			before[k] = v
		}
		if !f.settle(r, broken) || !f.ruled(r) {
			return false
		}
		for _, l := range c.References {
			to := record.links[l.Name]
			if l.Name == watched {
				to = f.value
				record.links[l.Name] = to
			}
			if to != nil && (to != before[l.Name] || l.Name == watched) {
				body[sentKey(l)] = s.ref(to)
			}
		}
		// Values the request cannot send cannot be arranged.
		for name := range record.fields {
			sent := slices.ContainsFunc(c.Fields, func(x model.Field) bool { return ident(x.Name) == name })
			if !sent {
				return false
			}
		}
		for _, x := range c.Fields {
			if value, ok := record.fields[ident(x.Name)]; ok && value != f.sent[x.Name] {
				body[createKey(x)] = value
				f.sent[x.Name] = value
			}
		}
		post := fmt.Sprintf("a.call(%s, \"POST\", \"/%s\", %%s).expect(201)", who, r.On.Plural)
		if broken < 0 {
			line, proves := w.wanted(f, r)
			s.add(post, literal(body))
			s.body = append(s.body, line)
			w.test(s, name+"_HappensOnCreate", "Creating with the value creates the "+words(r.Create.Name)+".", who == "me",
				append(proves, id("when", n, "on-create"))...)
		} else {
			s.add(post, literal(body))
			s.add("a.expectCount(0, %q)", count(r.Create))
			w.test(s, name+"_DoesNothingOnCreate", "The check fails, so nothing is created.", who == "me",
				id("when", n, "compare", broken))
		}
		return true
	}
	if !run(-1) {
		w.cannot(id("when", n, "on-create"), "no setup works")
		return
	}
	for j := range r.Compares {
		if !run(j) {
			w.cannot(id("when", n, "compare", j), "no setup makes only this fail")
		}
	}
}

// onUpdate tests a "when" file through a change.
func (w *writer) onUpdate(r *model.Reaction) {
	watched, name, n := r.Watch.Name(), exported(r.Name), r.Name
	i := slices.IndexFunc(w.m.Updates, func(u *model.Update) bool { return u.Entity == r.On && u.Sends(watched) })
	if i < 0 {
		return
	}
	u := w.m.Updates[i]
	g := slices.IndexFunc(u.Grants, func(g *model.Grant) bool { return slices.Contains(g.Names, watched) })
	who := "nil"
	if u.NeedsSignIn() {
		who = "me"
	}
	key := watched
	if r.Watch.IsLink() {
		key = watched + "-id"
	}

	arrange := func(broken int) (*firing, bool) {
		s, record, _, ok := w.updating(u, g)
		if !ok {
			return nil, false
		}
		f := &firing{s: s, record: record, watched: watched, sent: map[string]string{}}
		f.start(r)
		return f, f.settle(r, broken) && f.ruled(r)
	}
	patch := func(f *firing) {
		value := f.text
		if r.Watch.IsLink() {
			value = f.s.ref(f.value)
		}
		f.s.add("a.call(%s, \"PATCH\", fmt.Sprintf(\"/%s/%%d\", %s), row{%q: %s}).expect(200)",
			who, r.On.Plural, f.s.ref(f.record), lower(key), value)
	}
	// differs makes sure the record does not already hold the new value.
	differs := func(f *firing) bool {
		if r.Watch.IsLink() {
			return f.record.links[watched] != f.value
		}
		return f.record.fields[ident(watched)] != f.stored
	}

	f, ok := arrange(-1)
	if !ok || !differs(f) {
		w.cannot(id("when", n, "on-update"), "no setup works")
		return
	}
	line, proves := w.wanted(f, r)
	patch(f)
	f.s.body = append(f.s.body, line)
	w.test(f.s, name+"_Happens", "Setting the value creates the "+words(r.Create.Name)+".", who == "me",
		append(proves, id("when", n, "on-update"))...)

	for j := range r.Compares {
		f, ok := arrange(j)
		if !ok || !differs(f) {
			w.cannot(id("when", n, "compare", j), "no setup makes only this fail")
			continue
		}
		patch(f)
		f.s.add("a.expectCount(0, %q)", count(r.Create))
		w.test(f.s, name+"_DoesNothing", "The check fails, so nothing is created.", who == "me", id("when", n, "compare", j))
	}

	f, ok = arrange(-1)
	if !ok {
		w.cannot(id("when", n, "unchanged"), "no setup works")
		return
	}
	// The record already holds the value being sent.
	if r.Watch.IsLink() {
		if old := f.record.links[watched]; old != nil {
			f.value = old
		} else {
			f.record.links[watched] = f.value
		}
	} else {
		f.record.fields[ident(watched)] = f.stored
	}
	patch(f)
	f.s.add("a.expectCount(0, %q)", count(r.Create))
	w.test(f.s, name+"_Unchanged", "Sending the same value again is not a change.", who == "me", id("when", n, "unchanged"))
}
