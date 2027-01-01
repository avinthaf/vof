package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// ---- setting up records ----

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
	case len(c.Holds) > 0:
		return s.meetHolds(c, pass)
	case c.Member != nil:
		// The request names the group. Passing needs one of the options.
		s.meetAs(c, s.named(c, record, body), pass)
		return true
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
	case len(c.Holds) > 0:
		return "Not" + exported(c.Holds[0].Value)
	case c.Member != nil:
		return "NotIn" + exported(c.Member.Group)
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

// exact matches a whole error list holding one message.
func exact(message string) string { return strconv.Quote("[" + message + "]") }

// refused is the call that checks a refusal, message and all.
// It names the records the message reads, so the text is known.
func (w *writer) refused(s *scene, c *model.Check, status string) string {
	var pieces []string
	for _, part := range c.Message {
		if part.Field == "" {
			pieces = append(pieces, strconv.Quote(part.Text))
			continue
		}
		of := s.me
		if part.Through != nil {
			of = s.me.links[part.Through.Name]
		}
		if of == nil {
			return "expect(" + status + ")"
		}
		f := field(of.entity, part.Field)
		if !slices.Contains([]string{"text", "email", "enums", "number"}, f.Type) {
			return "expect(" + status + ")"
		}
		value := of.fields[ident(f.Name)]
		if value == "" {
			value, _ = plain(*f, of.name)
			of.fields[ident(f.Name)] = value
		}
		if f.Type == "number" {
			value = "fmt.Sprint(" + value + ")"
		}
		pieces = append(pieces, value)
	}
	return fmt.Sprintf("expect(%s, \"[\"+%s+\"]\")", status, strings.Join(pieces, "+"))
}

// statusOf is what a refusal answers.
func statusOf(c *model.Check, creating bool) string {
	if c.Member != nil || len(c.Holds) > 0 || !creating && c.Record != nil && c.Self {
		return "403"
	}
	return "409"
}

// ---- values ----

func count(e *model.Entity) string { return fmt.Sprintf("SELECT count(*) FROM %s", ident(e.Plural)) }

// sample is a good value: what the request sends, and what gets stored.
// Both are Go expressions.
func sample(f parser.Field) (send, stored string) {
	same := func(x string) (string, string) { return x, x }
	switch f.Type {
	case "email":
		return same(`"new@example.com"`)
	case "number":
		return "700001", `"700001"`
	case "decimal":
		return same(`"1234.50"`)
	case "yes-no":
		return "true", `"true"`
	case "date":
		return same(`"2027-02-01"`)
	case "datetime":
		return same(`"2027-02-01T10:00:00Z"`)
	case "time":
		return `"01:02:30"`, `"1 day 2 hours 30 minutes"`
	case "enums":
		// A value that is not the default shows the request was read.
		for _, v := range slices.Backward(f.Values) {
			if f.Default == nil || v != *f.Default {
				return same(strconv.Quote(v))
			}
		}
		return same(strconv.Quote(f.Values[0]))
	}
	return same(fmt.Sprintf("fit(%q, %d, %d)", "New "+f.Name, limit(f.AtLeast), limit(f.AtMost)))
}

// badValue is a value that breaks one rule of a field, and no other.
func badValue(f parser.Field, rule string) (string, bool) {
	address := "@x.co"
	switch rule {
	case "at-least":
		n := limit(f.AtLeast)
		if f.Type == "email" {
			return fmt.Sprintf("%q", "a@b.co"), n > len("a@b.co")
		}
		return fmt.Sprintf(`strings.Repeat("x", %d)`, n-1), n > 1
	case "at-most":
		n := limit(f.AtMost)
		if f.Type == "email" {
			return fmt.Sprintf(`strings.Repeat("x", %d)+%q`, n+1-len(address), address), n+1 > len(address)
		}
		return fmt.Sprintf(`strings.Repeat("x", %d)`, n+1), true
	case "email":
		return fmt.Sprintf("fit(%q, %d, %d)", "nonsense", limit(f.AtLeast), limit(f.AtMost)), true
	}
	return `"nonsense"`, true
}

// columnIs checks a stored value of the record with this ID expression.
func columnIs(e *model.Entity, record string, f parser.Field, stored string) string {
	return fmt.Sprintf("a.expectColumn(%q, %s, %q, %q, %s)", ident(e.Plural), record, ident(f.Name), sqlTypes[f.Type], stored)
}

func linkIs(e *model.Entity, record, link, to string) string {
	return fmt.Sprintf("a.expectColumn(%q, %s, %q, \"bigint\", %s)", ident(e.Plural), record, snake(link)+"_id", to)
}

func empty(e *model.Entity, record, column string) string {
	return fmt.Sprintf("a.expectEmpty(%q, %s, %q)", ident(e.Plural), record, column)
}

// logRow checks for one history row about a field.
func logRow(e *model.Entity, record, action, name string) string {
	return fmt.Sprintf("a.expectCount(1, \"SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND action = '%s' AND field = '%s'\", %s)",
		snake(e.Name), snake(e.Name), action, name, record)
}

// historyIs checks for the line that says who changed a value.
func historyIs(e *model.Entity, record, actor, name, from, to string) string {
	return fmt.Sprintf("a.expectCount(1, \"SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND actor_id = $2 "+
		"AND field = '%s' AND from_value = $3 AND to_value = $4\", %s, %s, %q, %q)",
		snake(e.Name), snake(e.Name), name, record, actor, from, to)
}

// notValue is one of the field's values, other than this one.
func notValue(f parser.Field, value string) string {
	for _, v := range f.Values {
		if v != value {
			return v
		}
	}
	return "old"
}

func isLogged(e *model.Entity, name string) bool {
	return slices.ContainsFunc(e.Log, func(l model.Logged) bool { return l.Name == name })
}

// ---- create ----

// arrange sets up a create request whose checks pass, except the one at "fail".
// It returns the new record as planned, and the request's keys.
func (w *writer) arrange(s *scene, c *model.Create, fail int) (*obj, map[string]string, bool) {
	body := map[string]string{}
	record := &obj{entity: c.Entity, links: map[string]*obj{}, fields: map[string]string{}}
	for i, check := range c.Checks {
		// Checks after the failing one are never reached, so they pair nobody.
		if fail >= 0 && i > fail && check.Member != nil {
			s.named(check, record, body)
			continue
		}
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
			body[createKey(f)], _ = sample(f.Field)
		}
	}
	for _, l := range c.References {
		if _, sent := body[sentKey(l)]; sent {
			continue
		}
		if l.Skippable {
			continue
		}
		to, decided := record.links[l.Name]
		if !decided || to == nil {
			to = s.new(l.Target)
			record.links[l.Name] = to
		}
		if !s.keep(record) && fail < 0 {
			return nil, nil, false
		}
		body[sentKey(l)] = s.ref(to)
	}
	// A link that cannot be skipped is part of every good request.
	if c.Self != nil && !c.Self.Optional {
		body[otherKey(c.Entity)] = s.ref(w.another(s, record, c.Self))
		for k, v := range linkValues(c.Self) {
			body[k] = v
		}
	}
	if c.Password != "" {
		body[c.Password] = "password"
	}
	return record, body, true
}

func (w *writer) create(c *model.Create) {
	e, n, name := c.Entity, c.Name, exported(c.Name)
	path := strconv.Quote("/" + e.Plural)
	who := "nil"
	if c.NeedsSignIn() {
		who = "me"
	}
	call := func(body map[string]string) string {
		return fmt.Sprintf("a.call(%s, \"POST\", %s, %s)", who, path, literal(body))
	}
	key := func(parts ...any) string { return id(append([]any{"create", n}, parts...)...) }

	s := w.scene()
	if _, _, ok := w.arrange(s, c, -1); !ok {
		for _, o := range w.need.all {
			if strings.HasPrefix(o.id, "create/"+n+"/") {
				w.cannot(o.id, "the checks contradict each other")
			}
		}
		return
	}

	// saved writes one request, then checks everything it stored.
	saved := func(test, comment string, all bool) {
		s := w.scene()
		record, body, _ := w.arrange(s, c, -1)
		proves := []string{key("works")}
		var checks []string
		add := func(line, proof string) {
			checks = append(checks, line)
			proves = append(proves, proof)
		}
		sent := map[string]bool{}
		for _, f := range c.Fields {
			send, stored := sample(f.Field)
			switch {
			case !f.Skippable || all:
				body[createKey(f)] = send
				sent[f.Name] = true
				add(columnIs(e, "made.id()", f.Field, stored), key("saved", f.Name))
				w.prove(name+"_"+test, unusedKey(w, e, f.Name)...)
			case f.Default != nil:
				add(defaultIs(e, f.Field), key("default", f.Name))
				proves = append(proves, key("omitted", f.Name))
			default:
				add(empty(e, "made.id()", ident(f.Name)), key("omitted", f.Name))
			}
		}
		// The app makes secrets, and keeps only a hash.
		for _, f := range e.Fields {
			if f.Type == "secret" {
				add(fmt.Sprintf("a.expectCount(1, \"SELECT count(*) FROM %s WHERE id = $1 AND %s ~ '^[0-9a-f]{64}$'\", made.id())",
					ident(e.Plural), ident(f.Name)), key("secret", f.Name))
			}
		}
		// Fields the caller cannot send still get their default.
		for _, f := range e.Fields {
			if f.Default != nil && !slices.ContainsFunc(c.Fields, func(x model.Field) bool { return x.Name == f.Name }) {
				add(defaultIs(e, f), key("default", f.Name))
			}
		}
		for _, l := range c.References {
			if !l.Skippable {
				sent[l.Name] = true
				add(linkIs(e, "made.id()", l.Name, s.ref(record.links[l.Name])), key("saved", l.Name))
			} else if !all {
				add(empty(e, "made.id()", snake(l.Name)+"_id"), key("omitted", l.Name))
			} else {
				to := s.new(l.Target)
				record.links[l.Name] = to
				if !s.keep(record) {
					w.cannot(key("saved", l.Name), "no setup keeps the rules")
					continue
				}
				body[sentKey(l)] = s.ref(to)
				sent[l.Name] = true
				add(linkIs(e, "made.id()", l.Name, s.ref(to)), key("saved", l.Name))
			}
			w.prove(name+"_"+test, unusedKey(w, e, l.Name)...)
		}
		for _, j := range c.Joins {
			add(pairIs(w.m, e, j, "made.id()", "me.id"), key("join"))
		}
		for _, set := range c.Sets {
			add(columnIs(w.m.SignIn, "me.id", set.Field, strconv.Quote(set.Value)), key("set", set.Field.Name))
			if isLogged(w.m.SignIn, set.Field.Name) {
				was := notValue(set.Field, set.Value)
				s.me.fields[ident(set.Field.Name)] = strconv.Quote(was)
				add(historyIs(w.m.SignIn, "me.id", "me.id", set.Field.Name, was, set.Value), key("set-log", set.Field.Name))
			}
		}
		for _, o := range c.Own {
			sent[o.Name] = true
			add(linkIs(e, "made.id()", o.Name, s.ref(record.links[o.Name])), key("own", o.Name))
			w.prove(name+"_"+test, unusedKey(w, e, o.Name)...)
		}
		for _, b := range c.Back {
			add(linkIs(w.m.SignIn, "me.id", b.Reference.Name, "made.id()"), key("back", b.Reference.Name))
			w.prove(name+"_"+test, unusedKey(w, w.m.SignIn, b.Reference.Name)...)
		}
		if e.LogCreation {
			for _, logged := range e.Log {
				if sent[logged.Name] {
					add(logRow(e, "made.id()", "created", logged.Name), key("log", logged.Name))
				}
			}
		}
		s.add("made := %s.expect(201)", call(body))
		s.add("a.expectCount(1, %q, made.id())", count(e)+" WHERE id = $1")
		s.body = append(s.body, checks...)
		if c.Password != "" && e == w.m.SignIn {
			s.add("a.call(nil, \"POST\", \"/login\", row{%q: %s, \"password\": password}).expect(204)",
				lower(e.SignIn), body[signInKey(c)])
			proves = append(proves, key("password-works"))
		}
		w.test(s, name+"_"+test, comment, who == "me", proves...)
	}
	saved("Works", "Everything sent is saved.", true)
	if slices.ContainsFunc(c.Fields, func(f model.Field) bool { return f.Skippable }) ||
		slices.ContainsFunc(c.References, func(l model.Link) bool { return l.Skippable }) {
		saved("LeavingOut", "Whatever may be left out gets its default.", false)
	}

	for i, check := range c.Checks {
		if check.Member != nil {
			for j := range check.Or {
				s := w.scene()
				s.choose[check] = j + 1
				_, body, ok := w.arrange(s, c, -1)
				if !ok {
					w.cannot(key("or", i, j+1), "no setup reaches it")
					continue
				}
				s.add("%s.expect(201)", call(body))
				w.test(s, name+"_"+optionName(check.Any()[j+1]), "This way of passing works too.", who == "me", key("or", i, j+1))
			}
			w.outsiders(check, name, key, i, func() (*scene, *obj, string, bool) {
				s := w.scene()
				record, body, ok := w.arrange(s, c, i)
				if !ok {
					return nil, nil, "", false
				}
				return s, record.links[check.Named.Name], call(body), true
			})
			continue
		}
		for j := 1; j < len(check.Holds); j++ {
			s := w.scene()
			s.choose[check] = j
			_, body, ok := w.arrange(s, c, -1)
			if !ok {
				w.cannot(key("or", i, j), "no setup reaches it")
				continue
			}
			s.add("%s.expect(201)", call(body))
			w.test(s, name+"_"+holdName(check.Holds[j]), "This way of passing works too.", who == "me", key("or", i, j))
		}
		s := w.scene()
		_, body, ok := w.arrange(s, c, i)
		if !ok {
			w.cannot(key("check", i), "it cannot fail on its own")
			continue
		}
		s.add("%s.%s", call(body), w.refused(s, check, statusOf(check, true)))
		w.countAll(s, e)
		w.test(s, name+"_"+describe(check), "The check refuses, and nothing is saved.", who == "me", key("check", i))
	}

	if c.NeedsSignIn() {
		s := w.scene()
		_, body, _ := w.arrange(s, c, -1)
		s.add("a.call(nil, \"POST\", %s, %s).expect(401)", path, literal(body))
		w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
	}

	// bad changes one key of a good request. An empty value leaves it out.
	bad := func(test, comment, sent, value, expect, proof string) {
		s := w.scene()
		_, body, _ := w.arrange(s, c, -1)
		if value == "" {
			delete(body, sent)
		} else {
			body[sent] = value
		}
		s.add("%s.%s", call(body), expect)
		w.test(s, name+"_"+test, comment, who == "me", proof)
	}
	for _, f := range c.Fields {
		sent, kind := createKey(f), exported(f.Name)
		if !f.Skippable && !f.Optional && f.Default == nil {
			bad("Missing"+kind, "A required value is left out.", sent, "", "expect(400)", key("required", f.Name))
		}
		for _, rule := range fieldRules(f.Field) {
			value, ok := badValue(f.Field, rule)
			if !ok {
				w.cannot(key(rule, f.Name), "no value breaks only this")
				continue
			}
			bad(kind+exported(rule), "This value is refused.", sent, value, "expect(400)", key(rule, f.Name))
		}
		if f.Unique {
			s := w.scene()
			_, body, _ := w.arrange(s, c, -1)
			send, stored := sample(f.Field)
			body[sent] = send
			s.add("a.new%s(row{%q: %s})", exported(e.Name), ident(f.Name), stored)
			s.add("%s.expect(409)", call(body))
			w.test(s, name+"_Taken"+kind, "The value is already used.", who == "me", key("unique", f.Name))
		}
	}
	if c.Self != nil {
		w.selfLinked(name, who == "me", key, linking{e: e, j: c.Self,
			start: func() (*scene, *obj, map[string]string) {
				s := w.scene()
				record, body, _ := w.arrange(s, c, -1)
				return s, record, body
			},
			send: func(_ *scene, _ *obj, body map[string]string) string { return call(body) }})
	}
	// A request that links two unlike records is refused, and says why.
	if i := slices.IndexFunc(w.m.Guards, func(g *model.Guard) bool { return g.Entity == e && g.Same != nil }); i >= 0 {
		for _, l := range c.References {
			if !slices.ContainsFunc(model.SelfLinks(e), func(x model.Reference) bool { return x.Name == l.Name }) {
				continue
			}
			s := w.scene()
			_, body, _ := w.arrange(s, c, -1)
			body[sentKey(l)] = s.ref(s.new(e.Name))
			s.add("%s.expect(409, %s)", call(body), exact(w.m.Guards[i].Message))
			w.test(s, name+"_Unlike"+exported(l.Name), "Records that differ cannot be linked.", who == "me",
				key("same", l.Name))
		}
	}
	if c.Password != "" {
		bad("ShortPassword", "The password is too short.", c.Password, `"short"`, "expect(400)", key("short-password"))
	}
	for _, l := range c.References {
		kind := exported(l.Name)
		if !l.Skippable && !l.Optional {
			bad("Missing"+kind, "A required link is left out.", sentKey(l), "", "expect(400)", key("required", l.Name))
		}
		if slices.ContainsFunc(c.Checks, func(x *model.Check) bool { return x.Sent != nil && x.Sent.Name == l.Name }) {
			// The check reads the record first, so it refuses before "unknown".
			bad("Unknown"+kind, "The linked record does not exist.", sentKey(l), "999999", "expect(409)", key("exists", l.Name))
			continue
		}
		bad("Unknown"+kind, "The linked record does not exist.", sentKey(l), "999999", "expect(422)", key("exists", l.Name))
	}
	for _, rule := range e.Rules {
		i := slices.IndexFunc(c.References, func(l model.Link) bool { return l.Name == rule.Link.Name })
		if i < 0 {
			w.cannot(key("rule", rule.Name), "the caller does not send %s", rule.Link.Name)
			continue
		}
		s := w.scene()
		record, body, ok := w.arrange(s, c, -1)
		if rule.Member != nil {
			if !ok || record.links[rule.Shared.Name] == nil {
				w.cannot(key("rule", rule.Name), "no setup breaks it")
				continue
			}
			// Someone who is not paired with the record's group.
			body[sentKey(c.References[i])] = s.ref(s.new(rule.Link.Target))
			s.add("%s.expect(409, %s)", call(body), exact(rule.Message))
			w.test(s, name+"_Breaks"+exported(rule.Link.Name)+"Rule", "The entity's rule refuses it.", who == "me", key("rule", rule.Name))
			continue
		}
		if ok && record.links[rule.Shared.Name] == nil {
			record.links[rule.Shared.Name] = s.new(rule.Shared.Target)
			ok = !slices.ContainsFunc(c.References, func(l model.Link) bool { return l.Name == rule.Shared.Name })
			if !ok {
				body[sentKey(c.References[slices.IndexFunc(c.References, func(l model.Link) bool { return l.Name == rule.Shared.Name })])] = s.ref(record.links[rule.Shared.Name])
				ok = true
			}
		}
		other := s.new(rule.Link.Target)
		if !ok || !set(other, rule.Theirs.Name, s.new(rule.Shared.Target)) {
			w.cannot(key("rule", rule.Name), "no setup breaks it")
			continue
		}
		body[sentKey(c.References[i])] = s.ref(other)
		s.add("%s.expect(409, %s)", call(body), exact(rule.Message))
		w.test(s, name+"_Breaks"+exported(rule.Link.Name)+"Rule", "The entity's rule refuses it.", who == "me", key("rule", rule.Name))
	}
}

func defaultIs(e *model.Entity, f parser.Field) string {
	if f.Type == "datetime" { // "now", or a while after it
		due := "now()"
		if f.Ahead > 0 {
			due += " + " + interval(f.Ahead)
		}
		return fmt.Sprintf("a.expectCount(1, \"SELECT count(*) FROM %s WHERE id = $1 AND %s > %s - interval '1 minute' AND %s < %s + interval '1 minute'\", made.id())",
			ident(e.Plural), ident(f.Name), due, ident(f.Name), due)
	}
	return columnIs(e, "made.id()", f, strconv.Quote(*f.Default))
}

func signInKey(c *model.Create) string {
	for _, f := range c.Fields {
		if f.Name == c.Entity.SignIn {
			return createKey(f)
		}
	}
	return lower(c.Entity.SignIn)
}

// unusedKey is empty: a written name never has an "unused" obligation.
func unusedKey(w *writer, e *model.Entity, name string) []string {
	if key := id("unused", e.Name, name); w.need.known[key] {
		return []string{key}
	}
	return nil
}

// countAll adds "nothing was saved" for an entity.
func (w *writer) countAll(s *scene, e *model.Entity) {
	n := 0
	for _, o := range s.all {
		if o.entity == e {
			n++
		}
	}
	s.add("a.expectCount(%d, %q)", n, count(e))
}

// ---- update ----

// updating sets up a record, passing grant "pass" and failing the others.
// A pass of -1 fails them all. "alone" reports whether only that grant passes.
func (w *writer) updating(u *model.Update, pass int) (s *scene, record *obj, alone, ok bool) {
	s = w.scene()
	record = s.new(u.Entity.Name)
	if pass >= 0 {
		for _, c := range u.Grants[pass].Checks {
			if !s.meet(c, record, map[string]string{}, true) {
				return s, record, false, false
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

// edit is one value to send, and how to check it was stored.
type edit struct {
	key, value string
	check      string // a line for afterwards
	to         *obj   // the new link, for a link
}

// changeOf prepares a new value for one field or link.
func (w *writer) changeOf(s *scene, record *obj, name string) (edit, bool) {
	e := record.entity
	if f := field(e, name); f != nil {
		send, stored := sample(*f)
		return edit{key: lower(name), value: send, check: columnIs(e, s.ref(record), *f, stored)}, true
	}
	r := reference(e, name)
	to := s.new(r.Target)
	// A record of the same kind must share what linked records share.
	for _, g := range w.m.Guards {
		if g.Same == nil || g.Entity != e || r.Target != e.Name {
			continue
		}
		shared := record.links[g.Same.Name]
		if shared == nil {
			shared = s.new(g.Same.Target)
			record.links[g.Same.Name] = shared
		}
		to.links[g.Same.Name] = shared
	}
	// Changing the shared link itself would break the links already made.
	if slices.ContainsFunc(w.m.Guards, func(g *model.Guard) bool {
		return g.Same != nil && g.Entity == e && g.Same.Name == name &&
			slices.ContainsFunc(model.SelfLinks(e), func(x model.Reference) bool { return record.links[x.Name] != nil })
	}) {
		return edit{}, false
	}
	for _, rule := range e.Rules {
		switch {
		case rule.Member != nil && name == rule.Link.Name:
			group := record.links[rule.Shared.Name]
			if group == nil {
				group = s.new(rule.Shared.Target)
				record.links[rule.Shared.Name] = group
			}
			s.pair(rule.Member, group, to)
		case name == rule.Link.Name:
			shared := record.links[rule.Shared.Name]
			if shared == nil {
				shared = s.new(rule.Shared.Target)
				record.links[rule.Shared.Name] = shared
			}
			if !set(to, rule.Theirs.Name, shared) {
				return edit{}, false
			}
		case name == rule.Shared.Name:
			if record.links[rule.Link.Name] != nil || !rule.Link.Optional {
				return edit{}, false // both would have to change
			}
		}
	}
	return edit{lower(name + "-id"), s.ref(to), linkIs(e, s.ref(record), name, s.ref(to)), to}, true
}

func (w *writer) update(u *model.Update) {
	e, n, name := u.Entity, u.Name, exported(u.Name)
	who := "nil"
	if u.NeedsSignIn() {
		who = "me"
	}
	key := func(parts ...any) string { return id(append([]any{"update", n}, parts...)...) }
	patch := func(s *scene, record *obj, by string, body map[string]string) string {
		return fmt.Sprintf("a.call(%s, \"PATCH\", fmt.Sprintf(\"/%s/%%d\", %s), %s)", by, e.Plural, s.ref(record), literal(body))
	}

	// holder maps each name to the first block that lists it and can be set up.
	holder := map[string]int{}
	for i, g := range u.Grants {
		kind := grantName(g, i)
		for _, target := range g.Names {
			s, record, _, ok := w.updating(u, i)
			if !ok {
				w.cannot(key(i, "may", target), "the block cannot be set up")
				continue
			}
			// Enough to test refusals, even if no good change exists.
			if _, seen := holder[target]; !seen {
				holder[target] = i
			}
			for _, rule := range e.Rules {
				needed := slices.ContainsFunc(g.Checks, func(c *model.Check) bool {
					return c.Record != nil && c.Record.Name == rule.Link.Name
				})
				if target == rule.Shared.Name && rule.Link.Optional && !needed {
					delete(record.links, rule.Link.Name)
				}
			}
			c, ok := w.changeOf(s, record, target)
			if !ok || !s.keep(record) {
				w.cannot(key(i, "may", target), "changing it alone would break a rule")
				continue
			}
			s.add("%s.expect(200)", patch(s, record, who, map[string]string{c.key: c.value}))
			s.body = append(s.body, c.check)
			proves := append([]string{key(i, "may", target)}, unusedKey(w, e, target)...)
			if isLogged(e, target) {
				s.add("%s", logRow(e, s.ref(record), "changed", target))
				proves = append(proves, id("log", e.Name, target))
			}
			w.test(s, name+"_"+kind+"Changes"+exported(target), "Whoever passes this block may change it.", who == "me", proves...)
		}

		var outside []string
		for _, x := range everyName(e) {
			if !slices.Contains(g.Names, x) {
				outside = append(outside, x)
			}
		}
		if len(outside) > 0 && len(g.Checks) > 0 {
			s, record, alone, ok := w.updating(u, i)
			c, found, status := edit{}, false, "403"
			// Prefer a name another block takes. Others are unknown keys.
			slices.SortStableFunc(outside, func(a, b string) int {
				switch {
				case u.Sends(a) == u.Sends(b):
					return 0
				case u.Sends(a):
					return -1
				}
				return 1
			})
			// A name no block takes is an unknown key, whatever its value.
			if x := outside[0]; ok && alone && !u.Sends(x) {
				c, found, status = edit{key: lower(x), value: "1"}, true, "400"
				if reference(e, x) != nil {
					c.key = lower(x + "-id")
				}
			}
			for _, x := range outside {
				if ok && alone && !found {
					if c, found = w.changeOf(s, record, x); found && !u.Sends(x) {
						status = "400"
					}
				}
			}
			switch {
			case !ok || !alone:
				w.cannot(key(i, "limited"), "it cannot be the only block that passes")
				w.cannot(key(i, "check", 0), "no caller can be shown it")
			case !found:
				w.cannot(key(i, "limited"), "nothing outside the list can be sent")
			case status == "400":
				s.add("%s.expect(400)", patch(s, record, who, map[string]string{c.key: c.value}))
				w.test(s, name+"_"+kind+"Limited", "No block takes this value.", who == "me", key(i, "limited"))
				w.cannot(key(i, "check", 0), "no other block takes a value it lacks")
			default:
				s.add("%s.%s", patch(s, record, who, map[string]string{c.key: c.value}), w.refused(s, g.Checks[0], "403"))
				for _, x := range outside[1:] {
					if !u.Sends(x) {
						continue
					}
					if more, ok := w.changeOf(s, record, x); ok && more.key != c.key {
						s.add("%s.%s", patch(s, record, who, map[string]string{more.key: more.value}), w.refused(s, g.Checks[0], "403"))
					}
				}
				w.test(s, name+"_"+kind+"Limited", "The block does not list this value.", who == "me",
					key(i, "limited"), key(i, "check", 0))
			}
		}
	}

	// A stranger is told what the first block says.
	for j, check := range u.Grants[0].Checks {
		s, record, alone, ok := w.updating(u, -1)
		if j > 0 {
			// Pass every other check of the first block.
			s = w.scene()
			record = s.new(e.Name)
			ok, alone = true, true
			for k, c := range u.Grants[0].Checks {
				ok = ok && s.meet(c, record, map[string]string{}, k != j)
			}
			for _, g := range u.Grants[1:] {
				alone = alone && len(g.Checks) > 0 && s.meet(g.Checks[0], record, map[string]string{}, false)
			}
			ok = ok && s.keep(record)
		}
		c, found := edit{}, false
		for _, x := range u.Grants[0].Names {
			if ok && alone && !found {
				c, found = w.changeOf(s, record, x)
			}
		}
		if !found {
			w.cannot(key(0, "check", j), "no caller can fail only this")
			continue
		}
		s.add("%s.%s", patch(s, record, who, map[string]string{c.key: c.value}), w.refused(s, check, statusOf(check, false)))
		w.test(s, name+"_Stranger", "Someone who passes no block is refused.", who == "me", key(0, "check", j))
	}
	for i, g := range u.Grants {
		for j := range g.Checks {
			w.cannot(key(i, "check", j), "callers only see the first block's messages")
		}
	}

	if u.NeedsSignIn() {
		s, record, _, ok := w.updating(u, 0)
		if ok {
			s.add("%s.expect(401)", patch(s, record, "nil", nil))
			w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
		}
	}
	if s, _, _, ok := w.updating(u, 0); ok {
		s.add("a.call(%s, \"PATCH\", \"/%s/999999\", nil).expect(404)", who, e.Plural)
		w.test(s, name+"_Missing", "There is no such record.", who == "me", key("missing"))
	}

	for i, g := range u.Grants {
		if g.Self == nil {
			continue
		}
		if _, _, _, ok := w.updating(u, i); ok {
			grant := func(parts ...any) string { return key(append([]any{i}, parts...)...) }
			w.selfLinked(name+"_"+grantName(g, i), who == "me", grant, linking{e: e, j: g.Self,
				start: func() (*scene, *obj, map[string]string) {
					s, record, _, _ := w.updating(u, i)
					return s, record, map[string]string{}
				},
				send: func(s *scene, record *obj, body map[string]string) string { return patch(s, record, who, body) }})
		}
	}
	// A block without the line cannot link.
	if j := grantSelf(u); j != nil {
		for i, g := range u.Grants {
			s, record, alone, ok := w.updating(u, i)
			if g.Self != nil || !ok || !alone || len(g.Checks) == 0 {
				continue
			}
			target := w.another(s, record, j)
			body := linkValues(j)
			body[otherKey(e)] = s.ref(target)
			s.add("%s", patch(s, record, who, body))
			s.add("%s", pairCount(e, j, 0, s.ref(record), s.ref(target), nil))
			w.test(s, name+"_"+grantName(g, i)+"CannotLink", "This block does not link records.", who == "me",
				key(i, "self-none"))
		}
	}

	for _, target := range everyName(e) {
		i, ok := holder[target]
		if !ok {
			continue
		}
		// send tries one value as whoever may change this name.
		send := func(test, comment, sent, value, expect, proof string, prepare func(*scene, *obj), after func(*scene, *obj)) {
			s, record, _, _ := w.updating(u, i)
			if prepare != nil {
				prepare(s, record)
				s.keep(record) // what was added must obey the rules too
			}
			s.add("%s.%s", patch(s, record, who, map[string]string{sent: value}), expect)
			if after != nil {
				after(s, record)
			}
			w.test(s, name+"_"+test, comment, who == "me", proof)
		}
		kind := exported(target)
		if f := field(e, target); f != nil {
			switch {
			case !f.Optional:
				send("Empty"+kind, "A required value cannot be emptied.", lower(target), "nil", "expect(400)", key("required", target), nil, nil)
			default:
				send("Clears"+kind, "An optional value can be emptied.", lower(target), "nil", "expect(200)", key("clear", target),
					func(s *scene, record *obj) { _, record.fields[ident(target)] = sample(*f) },
					func(s *scene, record *obj) { s.add("%s", empty(e, s.ref(record), ident(target))) })
			}
			for _, rule := range fieldRules(*f) {
				value, ok := badValue(*f, rule)
				if !ok {
					w.cannot(key(rule, target), "no value breaks only this")
					continue
				}
				send(kind+exported(rule), "This value is refused.", lower(target), value, "expect(400)", key(rule, target), nil, nil)
			}
			if f.Unique {
				_, stored := sample(*f)
				value, _ := sample(*f)
				send("Taken"+kind, "The value is already used.", lower(target), value, "expect(409)", key("unique", target),
					func(s *scene, record *obj) {
						other := s.new(e.Name)
						other.fields[ident(target)] = stored
						s.keep(other)
					}, nil)
			}
			continue
		}
		r := reference(e, target)
		sent := lower(target + "-id")
		// Asking about an unknown record may fail a check or a rule first.
		send("Unknown"+kind, "The linked record does not exist.", sent, "999999", "expect(422)", key("exists", target), nil, nil)
		if !r.Optional {
			send("Empty"+kind, "A required link cannot be emptied.", sent, "nil", "expect(400)", key("required", target), nil, nil)
			continue
		}
		send("Clears"+kind, "An optional link can be emptied.", sent, "nil", "expect(200)", key("clear", target),
			func(s *scene, record *obj) {
				if record.links[target] == nil {
					delete(record.links, target)
					if change, ok := w.changeOf(s, record, target); ok {
						record.links[target] = change.to
					}
				}
			},
			func(s *scene, record *obj) { s.add("%s", empty(e, s.ref(record), snake(target)+"_id")) })
	}

	for _, rule := range e.Rules {
		proof := key("rule", rule.Name)
		if !w.need.known[proof] {
			continue
		}
		i, ok := holder[rule.Link.Name]
		target := rule.Link.Name
		if !ok {
			i, ok = holder[rule.Shared.Name]
			target = rule.Shared.Name
		}
		if !ok {
			w.cannot(proof, "no block can send either side alone")
			continue
		}
		s, record, _, _ := w.updating(u, i)
		if record.links[rule.Shared.Name] == nil {
			record.links[rule.Shared.Name] = s.new(rule.Shared.Target)
		}
		var other *obj
		if target == rule.Link.Name {
			other = s.new(rule.Link.Target)
			// A new record is in no pair, which already breaks a membership rule.
			ok = rule.Member != nil || set(other, rule.Theirs.Name, s.new(rule.Shared.Target))
		} else {
			// Move the record away from what its link shares.
			if record.links[rule.Link.Name] == nil {
				to := s.new(rule.Link.Target)
				record.links[rule.Link.Name] = to
				ok = rule.Member != nil || set(to, rule.Theirs.Name, record.links[rule.Shared.Name])
			}
			other = s.new(rule.Shared.Target)
		}
		if !ok || !s.keep(record) {
			w.cannot(proof, "no setup breaks it")
			continue
		}
		s.add("%s.expect(409, %s)", patch(s, record, who, map[string]string{lower(target + "-id"): s.ref(other)}), exact(rule.Message))
		w.test(s, name+"_Breaks"+exported(rule.Link.Name)+"Rule", "The entity's rule refuses it.", who == "me", proof)
	}
}

// grantName names a grant after what its caller is.
func grantName(g *model.Grant, i int) string {
	for _, c := range g.Checks {
		if c.Record != nil {
			return exported(c.Record.Name)
		}
	}
	return fmt.Sprintf("Block%d", i+1)
}

// ---- delete ----

func (w *writer) remove(d *model.Delete) {
	e, n, name := d.Entity, d.Name, exported(d.Name)
	who := "nil"
	if d.NeedsSignIn() {
		who = "me"
	}
	key := func(parts ...any) string { return id(append([]any{"delete", n}, parts...)...) }
	arrange := func(fail int) (*scene, *obj, bool) {
		s := w.scene()
		record := s.new(e.Name)
		for i, c := range d.Checks {
			if !s.meet(c, record, map[string]string{}, i != fail) {
				return s, record, false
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
		for _, o := range w.need.all {
			if strings.HasPrefix(o.id, "delete/"+n+"/") {
				w.cannot(o.id, "the checks contradict each other")
			}
		}
		return
	}
	s.add("%s.expect(204)", remove(s, record, who))
	s.add("a.expectCount(0, %q, %s)", there, s.ref(record))
	proves := []string{key("works")}
	if e.LogDeletion {
		s.add("a.expectCount(1, \"SELECT count(*) FROM %s_logs WHERE %s_id = $1 AND action = 'deleted'\", %s)",
			snake(e.Name), snake(e.Name), s.ref(record))
		proves = append(proves, key("log"))
	}
	w.test(s, name+"_Works", "An allowed caller deletes the "+words(e.Name)+".", who == "me", proves...)

	for i, c := range d.Checks {
		s, record, ok := arrange(i)
		if !ok {
			w.cannot(key("check", i), "it cannot fail on its own")
			continue
		}
		s.add("%s.%s", remove(s, record, who), w.refused(s, c, statusOf(c, false)))
		s.add("a.expectCount(1, %q, %s)", there, s.ref(record))
		w.test(s, name+"_"+describe(c), "The check refuses, and the record stays.", who == "me", key("check", i))
	}
	if d.NeedsSignIn() {
		s, record, _ := arrange(-1)
		s.add("%s.expect(401)", remove(s, record, "nil"))
		w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
	}
	s, _, _ = arrange(-1)
	s.add("a.call(%s, \"DELETE\", \"/%s/999999\", nil).expect(404)", who, e.Plural)
	w.test(s, name+"_Missing", "There is no such record.", who == "me", key("missing"))

	// below tests what points at a record the delete removes.
	// The chain leads down to that record from the one deleted.
	var below func(chain []model.Reference, seen []string)
	below = func(chain []model.Reference, seen []string) {
		gone := seen[len(seen)-1]
		for _, child := range w.m.Entities {
			for _, r := range child.References {
				if r.Target != gone {
					continue
				}
				proof := key("child", child.Name, r.Name)
				s, record, _ := arrange(-1)
				// Build the records between, each removed by the one above.
				parent, fits := record, true
				for i, link := range chain {
					next := s.new(seen[i+1])
					next.links[link.Name] = parent
					fits = fits && s.keep(next)
					parent = next
				}
				other := s.new(child.Name)
				other.links[r.Name] = parent
				if !fits || !s.keep(other) {
					w.cannot(proof, "no setup keeps the rules")
					continue
				}
				there := count(child) + " WHERE id = $1"
				kind := exported(child.Name) + exported(r.Name)
				switch r.OnDelete {
				case "block":
					s.add("%s.expect(409)", remove(s, record, who))
					w.test(s, name+"_StillHas"+kind, "Another record still needs it.", who == "me", proof)
				case "delete":
					s.add("%s.expect(204)", remove(s, record, who))
					s.add("a.expectCount(0, %q, %s)", there, s.ref(other))
					w.test(s, name+"_Removes"+kind, "What points at it goes too.", who == "me", proof)
					if !slices.Contains(seen, child.Name) {
						below(append(slices.Clone(chain), r), append(slices.Clone(seen), child.Name))
					}
				default:
					s.add("%s.expect(204)", remove(s, record, who))
					s.add("%s", empty(child, s.ref(other), snake(r.Name)+"_id"))
					w.test(s, name+"_Empties"+kind, "What points at it is emptied.", who == "me", proof)
				}
			}
		}
	}
	below(nil, []string{e.Name})
}

// ---- list ----

func (w *writer) list(l *model.List) {
	e, n, name := l.Entity, l.Name, exported(l.Name)
	path := "/" + e.Plural
	key := func(part string) string { return id("list", n, part) }
	with := func(parts ...any) string { return id(append([]any{"list", n}, parts...)...) }

	// mine arranges n records that the caller should see.
	var group *obj // the record a named list is under
	mine := func(n int) (*scene, []*obj) {
		s := w.scene()
		owner := s.me
		switch {
		case l.Named:
			group = s.new(l.Owner.Target)
			owner = group
			for _, c := range l.Checks {
				s.meetAs(c, group, true)
			}
		case l.Through != nil:
			owner = s.new(l.Through.Target)
			s.me.links[l.Through.Name] = owner
		}
		var records []*obj
		for range n {
			r := s.new(e.Name)
			r.links[l.Owner.Name] = owner
			s.keep(r)
			for _, f := range l.Filters {
				s.meetAs(f, r, true)
			}
			records = append(records, r)
		}
		return s, records
	}
	// With a shared owner, the caller can be one of the records listed.
	self := 0
	if e == w.m.SignIn && l.Through != nil {
		self = 1
	}

	// to is the Go expression for the list's path, with these query values.
	to := func(s *scene, query string) string {
		if !l.Named {
			if query != "" {
				query = "?" + query
			}
			return strconv.Quote(path + query)
		}
		if query != "" {
			query = "&" + query
		}
		return fmt.Sprintf("fmt.Sprintf(%q, %s)", path+"?"+lower(l.Owner.Name+"-id")+"=%d"+query, s.ref(group))
	}

	w.ordered(l, mine, self, to)

	s, records := mine(2)
	stranger := s.new(e.Name)
	if stranger.links[l.Owner.Name] = s.new(l.Owner.Target); l.Owner.Target == w.m.SignIn.Name {
		s.keep(stranger)
	}
	// Passing the filters must not make another owner's record show.
	for _, f := range l.Filters {
		s.meetAs(f, stranger, true)
		s.keep(stranger)
	}
	s.add("got := a.call(me, \"GET\", %s, nil).expect(200).ids()", to(s, holding(l, 2+self)))
	s.add("if len(got) != %d || !slices.Contains(got, %s) || !slices.Contains(got, %s) || slices.Contains(got, %s) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}",
		2+self, s.ref(records[0]), s.ref(records[1]), s.ref(stranger))
	w.test(s, name+"_OnlyMine", "The list holds the caller's records and no others.", true, key("mine"))

	w.filtered(l, name, with, mine, to)

	if l.Named {
		for i, check := range l.Checks {
			// Only the checks before this one need to pass.
			reach := func() *scene {
				s := w.scene()
				group = s.new(l.Owner.Target)
				for _, before := range l.Checks[:i] {
					s.meetAs(before, group, true)
				}
				return s
			}
			for j := range check.Or {
				s := reach()
				s.choose[check] = j + 1
				s.meetAs(check, group, true)
				s.add("a.call(me, \"GET\", %s, nil).expect(200)", to(s, ""))
				w.test(s, name+"_"+optionName(check.Any()[j+1]), "This way of passing works too.", true, with("or", i, j+1))
			}
			w.outsiders(check, name, with, i, func() (*scene, *obj, string, bool) {
				s := reach()
				return s, group, fmt.Sprintf("a.call(me, \"GET\", %s, nil)", to(s, "")), true
			})
		}
		s, _ = mine(0)
		s.add("a.call(me, \"GET\", %q, nil).expect(400)", path)
		w.test(s, name+"_No"+exported(l.Owner.Name), "The caller must name one.", true, key("named"))
	}

	s, _ = mine(1)
	s.add("a.call(nil, \"GET\", %s, nil).expect(401)", to(s, ""))
	w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))

	s, _ = mine(0)
	s.add("a.call(me, \"GET\", %s, nil).expect(200)", to(s, fmt.Sprintf("pageSize=%d", l.Max)))
	s.add("a.call(me, \"GET\", %s, nil).expect(400)", to(s, fmt.Sprintf("pageSize=%d", l.Max+1)))
	w.test(s, name+"_PageTooBig", "More than the most allowed.", true, key("most"))

	s, _ = mine(l.Default + 1 - self)
	s.add("got := a.call(me, \"GET\", %s, nil).expect(200).ids()", to(s, ""))
	s.add("if len(got) != %d {\n\t\tt.Errorf(\"a page held %%d\", len(got))\n\t}", l.Default)
	w.test(s, name+"_DefaultPage", "Without a size, the usual number comes back.", true, key("default"))

	if l.Cursor {
		if l.Max < 2 {
			w.cannot(key("cursor"), "pages of one are not tried yet")
			return
		}
		s, _ = mine(3)
		s.add("first := a.call(me, \"GET\", %s, nil).expect(200)", to(s, "pageSize=2"))
		s.add("cursor, _ := first.body[\"nextCursor\"].(string)")
		s.add("rest := a.call(me, \"GET\", %s+cursor, nil).expect(200)", to(s, "pageSize=2&cursor="))
		s.add("seen := append(first.ids(), rest.ids()...)")
		s.add("slices.Sort(seen)")
		s.add("if len(first.ids()) != 2 || len(seen) != %d || len(slices.Compact(seen)) != %d {\n\t\tt.Errorf(\"pages held %%v\", seen)\n\t}",
			min(3+self, 4), min(3+self, 4))
		w.test(s, name+"_Pages", "Two pages hold everything once.", true, key("cursor"))
	}
}

// holding is the query for a page that fits n records.
func holding(l *model.List, n int) string {
	if l.Default < n {
		return fmt.Sprintf("pageSize=%d", min(n, l.Max))
	}
	return ""
}

// ordered checks that a list comes back in the order its file states.
func (w *writer) ordered(l *model.List, mine func(int) (*scene, []*obj), self int,
	to func(*scene, string) string) {
	proof := id("list", l.Name, "order")
	if l.Max < 3+self {
		w.cannot(proof, "the page is too small to show an order")
		return
	}
	s, records := mine(3)
	// The records go in as middle, lowest, highest.
	if f := l.OrderBy; f != nil {
		for i, rank := range []int{2, 1, 3} {
			value, ok := ranked(*f, rank)
			if !ok {
				w.cannot(proof, "%s values cannot be ranked", f.Type)
				return
			}
			records[i].fields[ident(f.Name)] = value
		}
		if self == 1 {
			value, ok := ranked(*f, 4)
			if !ok {
				w.cannot(proof, "too few %s values to rank", f.Type)
				return
			}
			s.me.fields[ident(f.Name)] = value
		}
	}
	lowest := []*obj{records[0], records[1], records[2]} // by ID
	if l.OrderBy != nil {
		lowest = []*obj{records[1], records[0], records[2]}
	}
	if self == 1 {
		// The caller is made last, so has the highest ID.
		lowest = append(lowest, s.me)
	}
	if l.Descending {
		slices.Reverse(lowest)
	}
	var want []string
	for _, o := range lowest {
		want = append(want, s.ref(o))
	}
	s.add("got := a.call(me, \"GET\", %s, nil).expect(200).ids()", to(s, holding(l, len(want))))
	s.add("if want := []int64{%s}; !slices.Equal(got, want) {\n\t\tt.Errorf(\"listed %%v, want %%v\", got, want)\n\t}", strings.Join(want, ", "))
	w.test(s, exported(l.Name)+"_InOrder", "The list is sorted as the file says.", true, proof)
}

// ranked is a value that sorts by its rank, from 1.
func ranked(f parser.Field, rank int) (string, bool) {
	letter := string(rune('a' + rank))
	switch f.Type {
	case "text":
		return fmt.Sprintf("fit(%q, %d, %d)", letter, limit(f.AtLeast), limit(f.AtMost)), true
	case "email":
		return strconv.Quote(letter + "@example.com"), true
	case "number":
		return strconv.Itoa(rank), true
	case "decimal":
		return strconv.Quote(strconv.Itoa(rank) + ".5"), true
	case "date", "datetime":
		return fmt.Sprintf("someTime().AddDate(0, 0, %d)", rank), true
	case "time":
		return fmt.Sprintf("%d*anHour", rank), true
	case "enums":
		sorted := slices.Clone(f.Values)
		slices.Sort(sorted)
		if rank > len(sorted) {
			return "", false
		}
		return strconv.Quote(sorted[rank-1]), true
	}
	return "", false
}

// ---- sign-in ----

func (w *writer) session() {
	e := w.m.SignIn
	if e == nil {
		return
	}
	s := w.scene()
	who := `"known@example.com"`
	if f := field(e, e.SignIn); f.Type != "email" {
		who = fmt.Sprintf("fit(%q, %d, %d)", "known", limit(f.AtLeast), limit(f.AtMost))
	}
	s.me.fields[ident(e.SignIn)] = who
	s.add("a.call(nil, \"POST\", \"/login\", row{%q: %s, \"password\": \"not-the-password\"}).expect(401)", lower(e.SignIn), who)
	w.test(s, "SignIn_WrongPassword", "A wrong password is refused.", false, "signin/wrong-password")

	method, path, ok := protected(w.m)
	if !ok {
		w.cannot("signin/sign-out", "no request needs a signed-in caller")
		return
	}
	s = w.scene()
	s.used[s.me] = true
	s.add("a.call(me, \"POST\", \"/logout\", nil).expect(204)")
	s.add("a.call(me, %q, %q, nil).expect(401)", method, path)
	w.test(s, "SignIn_SignOut", "After signing out, the session is gone.", true, "signin/sign-out")
}

// filtered tests each "check each": what it lets through and what it hides.
func (w *writer) filtered(l *model.List, name string, key func(...any) string,
	mine func(int) (*scene, []*obj), to func(*scene, string) string) {
	for i, f := range l.Filters {
		for j := range f.Or {
			s, _ := mine(0)
			s.choose[f] = j + 1
			r := s.new(l.Entity.Name)
			r.links[l.Owner.Name] = s.me.links[l.Through.Name]
			s.keep(r)
			for _, each := range l.Filters {
				s.meetAs(each, r, true)
			}
			s.add("if got := a.call(me, \"GET\", %s, nil).expect(200).ids(); !slices.Contains(got, %s) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}",
				to(s, ""), s.ref(r))
			w.test(s, name+"_"+optionName(f.Any()[j+1]), "This way of passing lists it too.", true, key("each-or", i, j+1))
		}

		hide := func(test, comment, wrong string, proof string) {
			s, records := mine(1)
			hidden := s.new(l.Entity.Name)
			hidden.links[l.Owner.Name] = records[0].links[l.Owner.Name]
			s.keep(hidden)
			for _, each := range l.Filters {
				s.meetAs(each, hidden, each != f)
			}
			if wrong != "" {
				for _, one := range f.Any() {
					if !one.Nobody {
						s.pair(one, hidden, s.me).values[ident(one.Field)] = wrong
						break
					}
				}
			}
			s.add("got := a.call(me, \"GET\", %s, nil).expect(200).ids()", to(s, ""))
			s.add("if !slices.Contains(got, %s) || slices.Contains(got, %s) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}",
				s.ref(records[0]), s.ref(hidden))
			w.test(s, name+"_"+test, comment, true, proof)
		}
		hide("Skips"+exported(l.Entity.Name), "One that fails the check is left out.", "", key("each", i))
		if wrong, ok := otherValue(f); ok {
			hide("SkipsWrong"+exported(f.Member.Field), "The wrong value is left out too.", wrong, key("each-wrong", i))
		}
	}
}

// single tests "get ... by id".
func (w *writer) single(one *model.Single) {
	e, n, name := one.Entity, one.Name, exported(one.Name)
	key := func(parts ...any) string { return id(append([]any{"one", n}, parts...)...) }
	path := "/" + e.Plural + "/%d"
	// reach sets up the checks before "stop" to pass, and a record.
	reach := func(stop int, choose map[*model.Check]int) (*scene, *obj, func(*model.Check) *obj) {
		s := w.scene()
		r := s.new(e.Name)
		for _, check := range one.Checks {
			if check.From != nil && r.links[check.From.Name] == nil {
				r.links[check.From.Name] = s.new(check.From.Target)
			}
		}
		s.keep(r)
		for check, side := range choose {
			s.choose[check] = side
		}
		// group is what a check asks about: the record, or one it links to.
		group := func(check *model.Check) *obj {
			if check.From != nil {
				return r.links[check.From.Name]
			}
			return r
		}
		for _, check := range one.Checks[:stop] {
			s.meetAs(check, group(check), true)
		}
		return s, r, group
	}
	get := func(s *scene, who string, r *obj) string {
		return fmt.Sprintf("a.call(%s, \"GET\", fmt.Sprintf(%q, %s), nil)", who, path, s.ref(r))
	}
	works := func(test, comment, proof string, choose map[*model.Check]int) {
		s, r, _ := reach(len(one.Checks), choose)
		s.add("got := %s.expect(200)", get(s, "me", r))
		s.add("if fmt.Sprintf(\"%%.0f\", got.body[\"id\"]) != fmt.Sprint(%s) {\n\t\tt.Errorf(\"got %%v\", got.body)\n\t}", s.ref(r))
		w.test(s, name+"_"+test, comment, true, proof)
	}
	works("Works", "The record comes back.", key("works"), nil)
	for i, check := range one.Checks {
		for j := range check.Or {
			works(optionName(check.Any()[j+1]), "This way of passing works too.", key("or", i, j+1),
				map[*model.Check]int{check: j + 1})
		}
		w.outsiders(check, name, key, i, func() (*scene, *obj, string, bool) {
			s, r, group := reach(i, nil)
			return s, group(check), get(s, "me", r), true
		})
		if check.From != nil && !hasNobody(check) {
			s, r, _ := reach(i, nil)
			s.meetAs(check, s.new(check.From.Target), true)
			s.add("%s.%s", get(s, "me", r), w.refused(s, check, "403"))
			w.test(s, name+"_InAnother"+exported(check.From.Target),
				"Passing for some other one is not enough.", true, key("other", i))
		}
	}

	// A check about the caller fails first, so a missing record stays hidden.
	status := 404
	for _, check := range one.Checks {
		if check.From != nil || !hasNobody(check) {
			status = 403
		}
	}
	s, _, _ := reach(0, nil)
	s.add("a.call(me, \"GET\", %q, nil).expect(%d)", "/"+e.Plural+"/999999", status)
	w.test(s, name+"_Missing", "There is no such record.", true, key("missing"))

	s, r, _ := reach(len(one.Checks), nil)
	s.add("%s.expect(401)", get(s, "nil", r))
	w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
}

// hasNobody reports a "no entity.user has" way of passing.
func hasNobody(c *model.Check) bool {
	return slices.ContainsFunc(c.Any(), func(m *model.Membership) bool { return m.Nobody })
}
