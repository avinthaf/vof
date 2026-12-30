package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// meet arranges the records so a check passes, or fails.
// It reports false when that contradicts what is already set.
func (s *scene) meet(c *model.Check, record *obj, body map[string]string, pass bool) bool {
	me := s.me
	// mine is the signed-in record's link, made if needed.
	mine := func() *obj {
		to, decided := me.links[c.Mine.Name]
		if !decided {
			to = s.new(c.Mine.Target)
			me.links[c.Mine.Name] = to
		}
		return to
	}
	switch {
	case c.Sent != nil:
		want := mine()
		if want == nil {
			return false
		}
		if !pass {
			want = s.new(c.Mine.Target)
		}
		other := s.new(c.Sent.Target)
		body[sentKey(*c.Sent)] = s.ref(other)
		return set(other, c.Theirs.Name, want)
	case c.Record == nil:
		if linked := !c.Absent == pass; linked {
			return mine() != nil
		}
		return set(me, c.Mine.Name, nil)
	case c.Self:
		to := me
		if !pass {
			to = s.new(me.entity.Name)
		}
		return set(record, c.Record.Name, to)
	default:
		want := mine()
		if want == nil {
			return false
		}
		if !pass {
			want = s.new(c.Mine.Target)
		}
		return set(record, c.Record.Name, want)
	}
}

func sentKey(l model.Link) string {
	if l.Key != "" {
		return l.Key
	}
	return lower(l.Name + "-id")
}

// describe names a test after the check that fails.
func describe(c *model.Check) string {
	switch {
	case c.Sent != nil:
		return "Other" + exported(c.Mine.Name) + "s" + exported(c.Sent.Name)
	case c.Record != nil && c.Self:
		return "Not" + exported(c.Record.Name)
	case c.Record != nil:
		return "Other" + exported(c.Record.Name)
	case c.Absent:
		return "Has" + exported(c.Mine.Name)
	}
	return "No" + exported(c.Mine.Name)
}

// expected is the call that checks a refusal: its status and fixed words.
func expected(c *model.Check, creating bool) string {
	status := "409"
	if !creating && c.Record != nil && c.Self {
		status = "403"
	}
	words := []string{status}
	for _, part := range c.Message {
		if part.Field == "" && strings.TrimSpace(part.Text) != "" {
			words = append(words, strconv.Quote(part.Text))
		}
	}
	return "expect(" + strings.Join(words, ", ") + ")"
}

func count(e *model.Entity) string { return fmt.Sprintf("SELECT count(*) FROM %s", ident(e.Plural)) }

func logged(e *model.Entity, action string) string {
	return fmt.Sprintf("SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND action = '%s'", snake(e.Name), snake(e.Name), action)
}

// arrange sets up a create request whose checks pass, except the one at "fail".
// It returns the new record as planned, and the request's keys.
func (w *writer) arrange(s *scene, c *model.Create, fail int) (*obj, map[string]string, bool) {
	body := map[string]string{}
	record := &obj{entity: c.Entity, links: map[string]*obj{}, fields: map[string]string{}}
	for i, check := range c.Checks {
		if !s.meet(check, record, body, i != fail) {
			return nil, nil, false
		}
	}
	for _, o := range c.Own {
		to := s.me
		if o.Through != nil {
			var decided bool
			if to, decided = s.me.links[o.Through.Name]; !decided {
				to = s.new(o.Through.Target)
				s.me.links[o.Through.Name] = to
			}
		}
		record.links[o.Name] = to
	}
	for _, f := range c.Fields {
		if !f.Skippable {
			key := f.Key
			if key == "" {
				key = lower(f.Name)
			}
			body[key] = sample(f.Field)
		}
	}
	for _, l := range c.References {
		if _, sent := body[sentKey(l)]; sent || l.Skippable {
			continue
		}
		to := s.new(l.Target)
		record.links[l.Name] = to
		if !s.keep(record) {
			return nil, nil, false
		}
		body[sentKey(l)] = s.ref(to)
	}
	if c.Password != "" {
		body[c.Password] = "password"
	}
	return record, body, true
}

func (w *writer) create(c *model.Create) {
	e, name := c.Entity, exported(c.Name)
	path := strconv.Quote("/" + e.Plural)
	who := "nil"
	if c.NeedsSignIn() {
		who = "me"
	}
	call := func(body map[string]string) string {
		return fmt.Sprintf("a.call(%s, \"POST\", %s, %s)", who, path, literal(body))
	}

	// The happy path.
	s := w.scene()
	record, body, ok := w.arrange(s, c, -1)
	if !ok {
		w.skip("any case: its checks contradict each other")
		return
	}
	s.add("made := %s.expect(201)", call(body))
	s.add("a.expectCount(1, %q, made.id())", count(e)+" WHERE id = $1")
	for _, o := range c.Own {
		s.add("a.expectCount(1, %q, made.id(), %s)",
			count(e)+fmt.Sprintf(" WHERE id = $1 AND %s_id = $2", snake(o.Name)), s.ref(record.links[o.Name]))
	}
	for _, b := range c.Back {
		s.add("a.expectCount(1, %q, me.id, made.id())",
			count(w.m.SignIn)+fmt.Sprintf(" WHERE id = $1 AND %s_id = $2", snake(b.Reference.Name)))
	}
	if e.LogCreation {
		s.add("a.expectCount(1, %q, made.id())",
			fmt.Sprintf("SELECT count(DISTINCT action) FROM %s_logs WHERE %s_id = $1 AND action = 'created'", snake(e.Name), snake(e.Name)))
	}
	w.test(s, name+"_Works", "A good request saves the "+words(e.Name)+".", who == "me")

	for i, check := range c.Checks {
		s := w.scene()
		_, body, ok := w.arrange(s, c, i)
		if !ok {
			w.skip("refusal by check %d: it cannot fail on its own", i+1)
			continue
		}
		s.add("%s.%s", call(body), expected(check, true))
		w.test(s, name+"_"+describe(check), "The check refuses, and nothing is saved.", who == "me")
		w.countUnchanged(s, e)
	}

	if c.NeedsSignIn() {
		s := w.scene()
		_, body, _ := w.arrange(s, c, -1)
		s.add("a.call(nil, \"POST\", %s, %s).expect(401)", path, literal(body))
		w.test(s, name+"_SignedOut", "Signed out is refused.", false)
	}

	// bad changes one key of a good request.
	bad := func(test, comment, key, value, expect string) {
		s := w.scene()
		_, body, _ := w.arrange(s, c, -1)
		if value == "" {
			delete(body, key)
		} else {
			body[key] = value
		}
		s.add("%s.%s", call(body), expect)
		w.test(s, name+"_"+test, comment, who == "me")
	}
	for _, f := range c.Fields {
		key, kind := f.Key, exported(f.Name)
		if key == "" {
			key = lower(f.Name)
		}
		if !f.Skippable && f.Default == nil && !f.Optional {
			bad("Missing"+kind, "A required value is left out.", key, "", "expect(400)")
		}
		if n := limit(f.AtMost); n > 0 {
			bad(kind+"TooLong", "One character over the limit.", key, fmt.Sprintf(`strings.Repeat("x", %d)`, n+1), "expect(400)")
		}
		if f.Type == "enums" {
			bad("Unknown"+kind, "Not one of the listed choices.", key, `"nonsense"`, "expect(400)")
		}
		if f.Type == "email" {
			bad("Bad"+kind, "Not an email address.", key, `"nonsense"`, "expect(400)")
		}
		if f.Unique {
			s := w.scene()
			_, body, _ := w.arrange(s, c, -1)
			s.add("a.new%s(row{%q: %s})", exported(e.Name), ident(f.Name), body[key])
			s.add("%s.expect(409)", call(body))
			w.test(s, name+"_Taken"+kind, "The value is already used.", who == "me")
		}
	}
	if c.Password != "" {
		bad("ShortPassword", "The password is too short.", c.Password, `"short"`, "expect(400)")
	}
	for _, f := range c.Fields {
		if limit(f.AtLeast) > 0 {
			w.skip("the minimum length of %s", f.Name)
		}
	}
	sentCheck := slices.ContainsFunc(c.Checks, func(x *model.Check) bool { return x.Sent != nil })
	for _, l := range c.References {
		if sentCheck {
			w.skip("an unknown %s: a check reads the linked record first", l.Name)
		} else {
			bad("Unknown"+exported(l.Name), "The linked record does not exist.", sentKey(l), "999999", "expect(422)")
		}
	}
	for _, rule := range e.Rules {
		i := slices.IndexFunc(c.References, func(l model.Link) bool { return l.Name == rule.Link.Name })
		if i < 0 {
			continue // the caller cannot break it here
		}
		s := w.scene()
		record, body, ok := w.arrange(s, c, -1)
		if !ok {
			w.skip("breaking %s: no setup works", rule.Name)
			continue
		}
		if record.links[rule.Shared.Name] == nil {
			record.links[rule.Shared.Name] = s.new(rule.Shared.Target)
		}
		other := s.new(rule.Link.Target)
		if !set(other, rule.Theirs.Name, s.new(rule.Shared.Target)) {
			w.skip("breaking %s: no setup works", rule.Name)
			continue
		}
		body[sentKey(c.References[i])] = s.ref(other)
		s.add("%s.expect(409, %q)", call(body), rule.Message)
		w.test(s, name+"_Breaks"+exported(rule.Link.Name)+"Rule", "The entity's rule refuses it.", who == "me")
	}
}

// countUnchanged adds "nothing was saved" to the last test.
func (w *writer) countUnchanged(s *scene, e *model.Entity) {
	n := 0
	for _, o := range s.all {
		if o.entity == e {
			n++
		}
	}
	last := len(w.cases) - 1
	w.cases[last] = strings.TrimSuffix(w.cases[last], "\n}\n") +
		fmt.Sprintf("\n\ta.expectCount(%d, %q)\n}\n", n, count(e))
}

// change is one value an update test can send.
type sent struct{ name, key, value, column string }

// sendable finds something to send among the names, preferring checkable fields.
func (w *writer) sendable(s *scene, record *obj, names []string) (sent, bool) {
	e := record.entity
	for _, logFirst := range []bool{true, false} {
		for _, name := range names {
			isLogged := slices.ContainsFunc(e.Log, func(l model.Logged) bool { return l.Name == name })
			if f := field(e, name); f != nil && comparableField(*f) && (!logFirst || isLogged) {
				return sent{name, lower(name), sample(*f), ident(name)}, true
			}
		}
	}
	for _, name := range names {
		if f := field(e, name); f != nil && !f.Unique {
			return sent{name, lower(name), sample(*f), ""}, true
		}
	}
	for _, name := range names {
		if r := reference(e, name); r != nil {
			return sent{name, lower(name + "-id"), s.ref(s.new(r.Target)), ""}, true
		}
	}
	return sent{}, false
}

// grantName names a grant after what its caller is.
func grantName(g *model.Grant, i int) string {
	for _, c := range g.Checks {
		if c.Record != nil {
			return exported(c.Record.Name)
		}
	}
	return fmt.Sprintf("Grant%d", i+1)
}

// updating sets up a record, passing grant "pass" and failing the others.
// A pass of -1 fails them all. "alone" reports whether only that grant passes.
func (w *writer) updating(u *model.Update, pass int) (s *scene, record *obj, alone, ok bool) {
	s = w.scene()
	record = s.new(u.Entity.Name)
	if pass >= 0 {
		for _, c := range u.Grants[pass].Checks {
			if !s.meet(c, record, map[string]string{}, true) {
				return nil, nil, false, false
			}
		}
	}
	alone = true
	for i, g := range u.Grants {
		if i == pass {
			continue
		}
		if len(g.Checks) == 0 || !s.meet(g.Checks[0], record, map[string]string{}, false) {
			alone = false
		}
	}
	return s, record, alone, s.keep(record)
}

func (w *writer) update(u *model.Update) {
	e, name := u.Entity, exported(u.Name)
	var every []string
	for _, f := range e.Fields {
		every = append(every, f.Name)
	}
	for _, r := range e.References {
		every = append(every, r.Name)
	}
	who := "nil"
	if u.NeedsSignIn() {
		who = "me"
	}
	patch := func(s *scene, record *obj, by string, body map[string]string) string {
		return fmt.Sprintf("a.call(%s, \"PATCH\", fmt.Sprintf(\"/%s/%%d\", %s), %s)", by, e.Plural, s.ref(record), literal(body))
	}

	for i, g := range u.Grants {
		s, record, _, ok := w.updating(u, i)
		if !ok {
			w.skip("block %d: it cannot be set up", i+1)
			continue
		}
		change, found := w.sendable(s, record, g.Names)
		if !found || !s.keep(record) {
			w.skip("block %d: nothing can be sent", i+1)
			continue
		}
		s.add("%s.expect(200)", patch(s, record, who, map[string]string{change.key: change.value}))
		if change.column != "" {
			s.add("a.expectCount(1, %q, %s, %s)", count(e)+fmt.Sprintf(" WHERE id = $1 AND %s::text = $2", change.column),
				s.ref(record), change.value)
			if slices.ContainsFunc(e.Log, func(l model.Logged) bool { return l.Name == change.name }) {
				s.add("a.expectCount(1, %q, %s)", logged(e, "changed"), s.ref(record))
			}
		}
		w.test(s, name+"_"+grantName(g, i)+"CanChange", "Whoever passes this block may change what it lists.", who == "me")
		if len(e.Log) > 0 && (change.column == "" || !slices.ContainsFunc(e.Log, func(l model.Logged) bool { return l.Name == change.name })) {
			w.skip("the history row for block %d", i+1)
		}

		// The same person may not change anything outside the list.
		s, record, alone, ok := w.updating(u, i)
		var outside []string
		for _, n := range every {
			if !slices.Contains(g.Names, n) {
				outside = append(outside, n)
			}
		}
		if len(outside) == 0 {
			continue // the block lists everything
		}
		if !ok || !alone || len(g.Checks) == 0 {
			w.skip("what block %d may not change: it cannot be the only block that passes", i+1)
			continue
		}
		if change, found := w.sendable(s, record, outside); found {
			s.add("%s.expect(403)", patch(s, record, who, map[string]string{change.key: change.value}))
			w.test(s, name+"_"+grantName(g, i)+"Limited", "The block does not list this value.", who == "me")
		} else {
			w.skip("what block %d may not change: nothing can be sent", i+1)
		}
	}

	if len(u.Grants) > 0 && len(u.Grants[0].Checks) > 0 {
		s, record, alone, ok := w.updating(u, -1)
		if !ok || !alone {
			w.skip("a caller who passes no block: it cannot be set up")
		} else {
			if change, found := w.sendable(s, record, u.Grants[0].Names); found {
				s.add("%s.%s", patch(s, record, who, map[string]string{change.key: change.value}),
					expected(u.Grants[0].Checks[0], false))
				w.test(s, name+"_Stranger", "Someone who passes no block is refused.", who == "me")
			} else {
				w.skip("a caller who passes no block: nothing can be sent")
			}
		}
	}

	for _, g := range u.Grants {
		for _, n := range g.Names {
			f := field(e, n)
			if f != nil && limit(f.AtLeast) > 0 {
				w.skip("the minimum length of %s", n)
			}
			if !slices.Contains(u.Grants[0].Names, n) {
				w.skip("bad values for %s, which the first block does not list", n)
			}
		}
	}

	s, record, _, ok := w.updating(u, 0)
	if !ok {
		w.skip("signed out, missing record and bad values: block 1 cannot be set up")
		return
	}
	if u.NeedsSignIn() {
		s.add("%s.expect(401)", patch(s, record, "nil", nil))
		w.test(s, name+"_SignedOut", "Signed out is refused.", false)
	}
	s, _, _, _ = w.updating(u, 0)
	s.add("a.call(%s, \"PATCH\", \"/%s/999999\", nil).expect(404)", who, e.Plural)
	w.test(s, name+"_Missing", "There is no such record.", who == "me")

	// bad sends one broken value, as whoever passes the first block.
	bad := func(test, comment, key, value, expect string) {
		s, record, _, _ := w.updating(u, 0)
		s.add("%s.%s", patch(s, record, who, map[string]string{key: value}), expect)
		w.test(s, name+"_"+test, comment, who == "me")
	}
	for _, n := range u.Grants[0].Names {
		f := field(e, n)
		if f == nil {
			continue
		}
		if !f.Optional {
			bad("Empty"+exported(n), "A required value cannot be emptied.", lower(n), "nil", "expect(400)")
		}
		if max := limit(f.AtMost); max > 0 {
			bad(exported(n)+"TooLong", "One character over the limit.", lower(n), fmt.Sprintf(`strings.Repeat("x", %d)`, max+1), "expect(400)")
		}
		if f.Type == "enums" {
			bad("Unknown"+exported(n), "Not one of the listed choices.", lower(n), `"nonsense"`, "expect(400)")
		}
	}
	for _, rule := range e.Rules {
		if !slices.Contains(u.Grants[0].Names, rule.Link.Name) {
			if u.Sends(rule.Link.Name) {
				w.skip("breaking %s: the first block cannot send %s", rule.Name, rule.Link.Name)
			}
			continue
		}
		s, record, _, _ := w.updating(u, 0)
		if record.links[rule.Shared.Name] == nil {
			record.links[rule.Shared.Name] = s.new(rule.Shared.Target)
		}
		other := s.new(rule.Link.Target)
		if !set(other, rule.Theirs.Name, s.new(rule.Shared.Target)) {
			w.skip("breaking %s: no setup works", rule.Name)
			continue
		}
		s.add("%s.expect(409, %q)", patch(s, record, who, map[string]string{lower(rule.Link.Name + "-id"): s.ref(other)}), rule.Message)
		w.test(s, name+"_Breaks"+exported(rule.Link.Name)+"Rule", "The entity's rule refuses it.", who == "me")
	}
}

func (w *writer) remove(d *model.Delete) {
	e, name := d.Entity, exported(d.Name)
	who := "nil"
	if d.NeedsSignIn() {
		who = "me"
	}
	arrange := func(fail int) (*scene, *obj, bool) {
		s := w.scene()
		record := s.new(e.Name)
		for i, c := range d.Checks {
			if !s.meet(c, record, map[string]string{}, i != fail) {
				return nil, nil, false
			}
		}
		return s, record, s.keep(record)
	}
	remove := func(s *scene, record *obj, by string) string {
		return fmt.Sprintf("a.call(%s, \"DELETE\", fmt.Sprintf(\"/%s/%%d\", %s), nil)", by, e.Plural, s.ref(record))
	}
	there := count(e) + " WHERE id = $1"

	s, record, ok := arrange(-1)
	if !ok {
		w.skip("any case: its checks contradict each other")
		return
	}
	s.add("%s.expect(204)", remove(s, record, who))
	s.add("a.expectCount(0, %q, %s)", there, s.ref(record))
	if e.LogDeletion {
		s.add("a.expectCount(1, %q, %s)", logged(e, "deleted"), s.ref(record))
	}
	w.test(s, name+"_Works", "An allowed caller deletes the "+words(e.Name)+".", who == "me")

	for i, c := range d.Checks {
		s, record, ok := arrange(i)
		if !ok {
			w.skip("refusal by check %d: it cannot fail on its own", i+1)
			continue
		}
		s.add("%s.%s", remove(s, record, who), expected(c, false))
		s.add("a.expectCount(1, %q, %s)", there, s.ref(record))
		w.test(s, name+"_"+describe(c), "The check refuses, and the record stays.", who == "me")
	}
	if d.NeedsSignIn() {
		s, record, _ := arrange(-1)
		s.add("%s.expect(401)", remove(s, record, "nil"))
		w.test(s, name+"_SignedOut", "Signed out is refused.", false)
	}
	s, _, _ = arrange(-1)
	s.add("a.call(%s, \"DELETE\", \"/%s/999999\", nil).expect(404)", who, e.Plural)
	w.test(s, name+"_Missing", "There is no such record.", who == "me")

	for _, child := range w.m.Entities {
		for _, r := range child.References {
			if r.Target != e.Name {
				continue
			}
			if r.OnDelete != "block" {
				w.skip("what deleting does to entity.%s.%s", child.Name, r.Name)
				continue
			}
			s, record, _ := arrange(-1)
			other := s.new(child.Name)
			other.links[r.Name] = record
			if !s.keep(other) {
				w.skip("deleting while entity.%s still needs it: no setup works", child.Name)
				continue
			}
			s.add("%s.expect(409)", remove(s, record, who))
			w.test(s, name+"_StillHas"+exported(child.Name), "Another record still needs it.", who == "me")
		}
	}
}

func (w *writer) list(l *model.List) {
	e, name := l.Entity, exported(l.Name)
	path := "/" + e.Plural

	// mine arranges n records that the caller should see.
	mine := func(n int) (*scene, []*obj, *obj) {
		s := w.scene()
		owner := s.me
		if l.Through != nil {
			owner = s.new(l.Through.Target)
			s.me.links[l.Through.Name] = owner
		}
		var records []*obj
		for range n {
			r := s.new(e.Name)
			r.links[l.Owner.Name] = owner
			s.keep(r)
			records = append(records, r)
		}
		return s, records, owner
	}
	// With a shared owner, the caller can be one of the records listed.
	self := 0
	if e == w.m.SignIn && l.Through != nil {
		self = 1
	}

	w.ordered(l, mine, self)

	s, records, _ := mine(2)
	stranger := s.new(e.Name)
	if stranger.links[l.Owner.Name] = s.new(l.Owner.Target); l.Owner.Target == w.m.SignIn.Name {
		s.keep(stranger)
	}
	s.add("got := a.call(me, \"GET\", %q, nil).expect(200).ids()", path)
	s.add("if len(got) != %d || !slices.Contains(got, %s) || !slices.Contains(got, %s) || slices.Contains(got, %s) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}",
		2+self, s.ref(records[0]), s.ref(records[1]), s.ref(stranger))
	w.test(s, name+"_OnlyMine", "The list holds the caller's records and no others.", true)

	s, _, _ = mine(1)
	s.add("a.call(nil, \"GET\", %q, nil).expect(401)", path)
	w.test(s, name+"_SignedOut", "Signed out is refused.", false)

	s, _, _ = mine(0)
	s.add("a.call(me, \"GET\", %q, nil).expect(400)", fmt.Sprintf("%s?pageSize=%d", path, l.Max+1))
	w.test(s, name+"_PageTooBig", "More than the most allowed.", true)

	if l.Cursor {
		s, _, _ = mine(3)
		s.add("first := a.call(me, \"GET\", %q, nil).expect(200)", path+"?pageSize=2")
		s.add("cursor, _ := first.body[\"nextCursor\"].(string)")
		s.add("rest := a.call(me, \"GET\", %q+cursor, nil).expect(200)", path+"?pageSize=2&cursor=")
		s.add("seen := append(first.ids(), rest.ids()...)")
		s.add("slices.Sort(seen)")
		s.add("if len(first.ids()) != 2 || len(seen) != %d || len(slices.Compact(seen)) != %d || rest.body[\"nextCursor\"] != nil {\n\t\tt.Errorf(\"pages held %%v\", seen)\n\t}",
			3+self, 3+self)
		w.test(s, name+"_Pages", "Two pages hold everything once.", true)
	}
}

// ordered checks that a list comes back in the order its file states.
func (w *writer) ordered(l *model.List, mine func(int) (*scene, []*obj, *obj), self int) {
	s, records, _ := mine(3)
	// The records go in as middle, lowest, highest.
	if f := l.OrderBy; f != nil {
		for i, rank := range []int{2, 1, 3} {
			value, ok := ranked(*f, rank)
			if !ok {
				w.skip("the order of the results: %s values cannot be ranked yet", f.Type)
				return
			}
			records[i].fields[ident(f.Name)] = value
		}
		if self == 1 {
			value, _ := ranked(*f, 4)
			s.me.fields[ident(f.Name)] = value
		}
	}
	lowest := []*obj{records[0], records[1], records[2]} // by ID
	if l.OrderBy != nil {
		lowest = []*obj{records[1], records[0], records[2]}
	}
	if self == 1 {
		lowest = append(lowest, s.me)
	}
	if l.Descending {
		slices.Reverse(lowest)
	}
	var want []string
	for _, o := range lowest {
		want = append(want, s.ref(o))
	}
	s.add("got := a.call(me, \"GET\", %q, nil).expect(200).ids()", "/"+l.Entity.Plural)
	s.add("if want := []int64{%s}; !slices.Equal(got, want) {\n\t\tt.Errorf(\"listed %%v, want %%v\", got, want)\n\t}", strings.Join(want, ", "))
	w.test(s, exported(l.Name)+"_InOrder", "The list is sorted as the file says.", true)
}

// ranked is a value that sorts by its rank.
func ranked(f parser.Field, rank int) (string, bool) {
	letter := string(rune('a' + rank))
	switch f.Type {
	case "text":
		return fmt.Sprintf("fit(%q, %d, %d)", letter, limit(f.AtLeast), limit(f.AtMost)), true
	case "email":
		return strconv.Quote(letter + "@example.com"), true
	case "number":
		return strconv.Itoa(rank), true
	case "date", "datetime":
		return fmt.Sprintf("someTime().AddDate(0, 0, %d)", rank), true
	case "time":
		return fmt.Sprintf("%d*anHour", rank), true
	}
	return "", false
}

// plain is a database value and the text a "when" file writes for it.
func plain(f parser.Field, of string) (stored, written string) {
	switch f.Type {
	case "email":
		text := strconv.Quote("of-" + of + "@example.com")
		return text, text
	case "number":
		return "5", `"5"`
	case "enums":
		text := strconv.Quote(f.Values[0])
		return text, text
	}
	text := fmt.Sprintf("fit(%q, %d, %d)", f.Name+" of "+of, limit(f.AtLeast), limit(f.AtMost))
	return text, text
}

// written works out what a "when" file puts in one field of the new record.
// "sent" holds the text of values that came in the request.
func (s *scene) written(v model.Value, record, value *obj, watched string, sent map[string]string) (string, bool) {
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
		of := record
		if src.Through {
			if of = record.links[src.Link.Name]; src.Link.Name == watched {
				of = value
			}
		}
		if of == nil {
			return "", false
		}
		if text, ok := sent[src.Field.Name]; ok && !src.Through {
			pieces = append(pieces, text)
			continue
		}
		stored, text := plain(*src.Field, of.name)
		of.fields[ident(src.Field.Name)] = stored
		pieces = append(pieces, text)
	}
	return strings.Join(pieces, " + "), len(pieces) > 0
}

// happened checks that the new record exists, with the links and text expected.
func (w *writer) happened(s *scene, r *model.Reaction, record, value *obj, sent map[string]string) {
	var where, args []string
	match := func(column, expression string) {
		args = append(args, expression)
		where = append(where, fmt.Sprintf("%s = $%d", column, len(args)))
	}
	watched := r.Watch.Link.Name
	for _, v := range r.Values {
		if v.Link != nil && v.From != nil && v.From.IsLink() {
			from := record.links[v.From.Link.Name]
			if v.From.Link.Name == watched {
				from = value
			}
			if from != nil {
				match(snake(v.Link.Name)+"_id", s.ref(from))
				continue
			}
		}
		if v.Field != nil {
			if text, ok := s.written(v, record, value, watched, sent); ok {
				match(ident(v.Field.Name), text)
				continue
			}
		}
		name := ""
		if v.Field != nil {
			name = v.Field.Name
		} else {
			name = v.Link.Name
		}
		w.skip("what is written to the new %s's %s", words(r.Create.Name), name)
	}
	query := count(r.Create)
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	s.add("a.expectCount(1, %s)", strings.Join(append([]string{strconv.Quote(query)}, args...), ", "))
}

// onCreate tests a "when" file through the request that creates the record.
// It reports false when no create request sends the watched link.
func (w *writer) onCreate(r *model.Reaction) bool {
	watched, name := r.Watch.Link.Name, exported(r.Name)
	sends := func(l model.Link) bool { return l.Name == watched }
	i := slices.IndexFunc(w.m.Creates, func(c *model.Create) bool {
		return c.Entity == r.On && slices.ContainsFunc(c.References, sends)
	})
	if i < 0 {
		return false
	}
	c := w.m.Creates[i]
	link := c.References[slices.IndexFunc(c.References, sends)]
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
		var value *obj
		for j, compare := range r.Compares {
			other := compare.Left.Link.Name
			if other == watched {
				other = compare.Right.Link.Name
			}
			if record.links[other] == nil {
				return false // the request does not decide it
			}
			if compare.Not == (j == broken) {
				value = record.links[other]
			}
		}
		if value == nil {
			value = s.new(link.Target)
		}
		record.links[watched] = value
		if !s.keep(record) {
			return false
		}
		body[sentKey(link)] = s.ref(value)
		sent := map[string]string{}
		for _, f := range c.Fields {
			key := f.Key
			if key == "" {
				key = lower(f.Name)
			}
			if expression, ok := body[key]; ok {
				if f.Type == "number" {
					expression = strconv.Quote(expression)
				}
				sent[f.Name] = expression
			}
		}
		s.add("a.call(%s, \"POST\", \"/%s\", %s).expect(201)", who, r.On.Plural, literal(body))
		if broken < 0 {
			w.happened(s, r, record, value, sent)
			w.test(s, name+"_HappensOnCreate", "Creating with the value creates the "+words(r.Create.Name)+".", who == "me")
		} else {
			s.add("a.expectCount(0, %q)", count(r.Create))
			w.test(s, name+"_DoesNothingOnCreate", "The check fails, so nothing is created.", who == "me")
		}
		return true
	}
	if !run(-1) {
		w.skip("setting %s while creating the %s: no setup works", watched, words(r.On.Name))
		return true
	}
	for j := range r.Compares {
		if !run(j) {
			w.skip("doing nothing on create when check %d fails: no setup works", j+1)
		}
	}
	return true
}

func (w *writer) reaction(r *model.Reaction) {
	name, target := exported(r.Name), r.Create
	for _, other := range w.m.Reactions {
		if other != r && other.Create == target {
			w.skip("any case: another \"when\" file also creates entity.%s", target.Name)
			return
		}
	}
	if !r.Watch.IsLink() {
		w.skip("any case: only watching a link is tested so far")
		return
	}
	watched := r.Watch.Link.Name
	for _, c := range r.Compares {
		if !c.Left.IsLink() || !c.Right.IsLink() {
			w.skip("any case: only comparing links is tested so far")
			return
		}
	}
	created := w.onCreate(r)
	i := slices.IndexFunc(w.m.Updates, func(u *model.Update) bool { return u.Entity == r.On && u.Sends(watched) })
	if i < 0 {
		if !created {
			w.skip("any case: no scenario sends %s", watched)
		}
		return
	}
	u := w.m.Updates[i]
	g := slices.IndexFunc(u.Grants, func(g *model.Grant) bool { return slices.Contains(g.Names, watched) })
	who := "nil"
	if u.NeedsSignIn() {
		who = "me"
	}

	// arrange picks the new value so every comparison holds, or the one at "break" does not.
	arrange := func(broken int) (*scene, *obj, *obj, bool) {
		s, record, _, ok := w.updating(u, g)
		if !ok {
			return nil, nil, nil, false
		}
		var value *obj
		for j, c := range r.Compares {
			other := c.Left.Link.Name
			if other == watched {
				other = c.Right.Link.Name
			}
			if c.Left.Link.Name != watched && c.Right.Link.Name != watched {
				return nil, nil, nil, false
			}
			if record.links[other] == nil {
				record.links[other] = s.new(r.Watch.Link.Target)
			}
			same := c.Not == (j == broken) // whether the two should match
			if same {
				value = record.links[other]
			}
		}
		if value == nil {
			value = s.new(r.Watch.Link.Target)
		}
		for _, rule := range r.On.Rules {
			if rule.Link.Name != watched {
				continue
			}
			if record.links[rule.Shared.Name] == nil {
				record.links[rule.Shared.Name] = s.new(rule.Shared.Target)
			}
			if !set(value, rule.Theirs.Name, record.links[rule.Shared.Name]) {
				return nil, nil, nil, false
			}
		}
		return s, record, value, s.keep(record)
	}
	patch := func(s *scene, record, value *obj) {
		s.add("a.call(%s, \"PATCH\", fmt.Sprintf(\"/%s/%%d\", %s), row{%q: %s}).expect(200)",
			who, r.On.Plural, s.ref(record), lower(watched+"-id"), s.ref(value))
	}

	s, record, value, ok := arrange(-1)
	if !ok {
		w.skip("any case: no setup makes it happen")
		return
	}
	patch(s, record, value)
	w.happened(s, r, record, value, nil)
	w.test(s, name+"_Happens", "Setting the value creates the "+words(target.Name)+".", who == "me")

	for j := range r.Compares {
		s, record, value, ok := arrange(j)
		if !ok {
			w.skip("doing nothing when check %d fails: no setup works", j+1)
			continue
		}
		patch(s, record, value)
		s.add("a.expectCount(0, %q)", count(target))
		w.test(s, name+"_DoesNothing", "The check fails, so nothing is created.", who == "me")
	}

	s, record, value, ok = arrange(-1)
	if ok {
		// The setup may already have filled the link. Then send that one back.
		if old := record.links[watched]; old != nil {
			value = old
		} else {
			record.links[watched] = value
		}
		patch(s, record, value)
		s.add("a.expectCount(0, %q)", count(target))
		w.test(s, name+"_Unchanged", "Sending the same value again is not a change.", who == "me")
	} else {
		w.skip("sending the same value again: no setup works")
	}
}
