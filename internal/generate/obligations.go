package generate

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// An obligation is one promise a .vf line makes.
// This list is built from the model alone, never from the tests.
// So a case the test writer forgets still shows up, as untested.
type obligation struct{ id, at, text string }

type ledger struct {
	all    []obligation
	known  map[string]bool
	proven map[string]string // id to the test that proves it
	why    map[string]string // id to why no test could
}

func id(parts ...any) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = fmt.Sprint(p)
	}
	return strings.Join(out, "/")
}

func at(path string, line int) string { return fmt.Sprintf("%s:%d", filepath.Base(path), line) }

func (l *ledger) need(key, where, format string, args ...any) {
	if !l.known[key] {
		l.known[key] = true
		l.all = append(l.all, obligation{key, where, fmt.Sprintf(format, args...)})
	}
}

// fieldRules names what a field's line says about a value someone sends.
func fieldRules(f parser.Field) []string {
	var out []string
	if f.AtLeast != nil {
		out = append(out, "at-least")
	}
	if f.AtMost != nil {
		out = append(out, "at-most")
	}
	switch f.Type {
	case "enums":
		out = append(out, "choices")
	case "email":
		out = append(out, "email")
	case "number", "decimal", "yes-no", "date", "datetime", "time":
		out = append(out, "format")
	}
	return out
}

func ruleText(f parser.Field, rule string) string {
	switch rule {
	case "at-least":
		return fmt.Sprintf("%s needs at least %d characters", f.Name, *f.AtLeast)
	case "at-most":
		return fmt.Sprintf("%s allows at most %d characters", f.Name, *f.AtMost)
	case "choices":
		return f.Name + " refuses values that are not listed"
	case "email":
		return f.Name + " must be an email address"
	}
	return f.Name + " refuses a badly written " + f.Type
}

func createKey(f model.Field) string {
	if f.Key != "" {
		return f.Key
	}
	return lower(f.Name)
}

// everyName lists an entity's fields, then its links.
func everyName(e *model.Entity) []string {
	var out []string
	for _, f := range e.Fields {
		out = append(out, f.Name)
	}
	for _, r := range e.References {
		out = append(out, r.Name)
	}
	return out
}

// protected finds a request that needs a signed-in caller.
func protected(m *model.Model) (method, path string, ok bool) {
	for _, l := range m.Lists {
		return "GET", "/" + l.Entity.Plural, true
	}
	for _, c := range m.Creates {
		if c.NeedsSignIn() {
			return "POST", "/" + c.Entity.Plural, true
		}
	}
	for _, u := range m.Updates {
		if u.NeedsSignIn() {
			return "PATCH", "/" + u.Entity.Plural + "/1", true
		}
	}
	for _, d := range m.Deletes {
		if d.NeedsSignIn() {
			return "DELETE", "/" + d.Entity.Plural + "/1", true
		}
	}
	return "", "", false
}

// removed lists the entities that deleting e can remove records of.
func removed(m *model.Model, e *model.Entity) []*model.Entity {
	out := []*model.Entity{e}
	for i := 0; i < len(out); i++ {
		for _, child := range m.Entities {
			for _, r := range child.References {
				if r.Target == out[i].Name && r.OnDelete == "delete" && !slices.Contains(out, child) {
					out = append(out, child)
				}
			}
		}
	}
	return out
}

func obligations(m *model.Model) *ledger {
	l := &ledger{known: map[string]bool{}, proven: map[string]string{}, why: map[string]string{}}
	entity := map[string]*model.Entity{}
	for _, e := range m.Entities {
		entity[e.Name] = e
	}

	if e := m.SignIn; e != nil {
		where := at(e.Path, e.SignInLine)
		l.need("signin/wrong-password", where, "a wrong password is refused")
		l.need("signin/sign-out", where, "signing out ends the session")
	}

	l.links(m)

	for _, c := range m.Creates {
		e, n := c.Entity, c.Name
		here := at(c.Path, c.Line)
		l.need(id("create", n, "works"), here, "%s saves the %s", n, words(e.Name))
		if c.NeedsSignIn() {
			l.need(id("create", n, "signed-out"), here, "%s refuses a signed-out caller", n)
		}
		for i, check := range c.Checks {
			l.need(id("create", n, "check", i), at(c.Path, check.Line), "%s: this check refuses with its message", n)
			for j := 1; j < len(check.Holds); j++ {
				l.need(id("create", n, "or", i, j), at(c.Path, check.Line), "%s: each side of \"or\" passes", n)
			}
			if check.Member != nil {
				if _, ok := otherValue(check); ok {
					l.need(id("create", n, "wrong", i), at(c.Path, check.Line), "%s: the wrong %s is refused", n, check.Member.Field)
				}
				for j := range check.Or {
					l.need(id("create", n, "or", i, j+1), at(c.Path, check.Line), "%s: each side of \"or\" passes", n)
				}
			}
		}
		for _, j := range c.Joins {
			l.need(id("create", n, "join"), at(c.Path, j.Line), "%s pairs the new %s with the caller", n, words(e.Name))
		}
		for _, set := range c.Sets {
			l.need(id("create", n, "set", set.Field.Name), at(c.Path, set.Line), "%s sets the caller's %s", n, set.Field.Name)
			if m.SignIn.LogsName(set.Field.Name) {
				l.need(id("create", n, "set-log", set.Field.Name), at(c.Path, set.Line), "%s logs the change to %s", n, set.Field.Name)
			}
		}
		if c.Self != nil {
			l.linkKeys(m, e, c.Self, n, at(c.Path, c.Self.Line), false,
				func(parts ...any) string { return id(append([]any{"create", n}, parts...)...) })
		}
		for _, r := range c.References {
			if i := slices.IndexFunc(m.Guards, func(g *model.Guard) bool { return g.Entity == e && g.Same != nil }); i >= 0 &&
				slices.ContainsFunc(model.SelfLinks(e), func(x model.Reference) bool { return x.Name == r.Name }) {
				g := m.Guards[i]
				l.need(id("create", n, "same", r.Name), at(g.Path, g.Line), "%s refuses an unlike %s", n, r.Name)
			}
		}
		for _, o := range c.Own {
			l.need(id("create", n, "own", o.Name), at(c.Path, o.Line), "%s links the new record's %s", n, o.Name)
		}
		for _, b := range c.Back {
			l.need(id("create", n, "back", b.Reference.Name), at(c.Path, b.Line), "%s links the caller to the new %s", n, b.Reference.Name)
		}
		sent := map[string]bool{}
		for _, f := range c.Fields {
			sent[f.Name] = true
			line := at(e.Path, f.Line)
			l.need(id("create", n, "saved", f.Name), here, "%s saves the %s sent", n, f.Name)
			if f.Skippable {
				l.need(id("create", n, "omitted", f.Name), here, "%s lets %s be left out", n, f.Name)
			} else if !f.Optional && f.Default == nil {
				l.need(id("create", n, "required", f.Name), line, "%s requires %s", n, f.Name)
			}
			for _, rule := range fieldRules(f.Field) {
				l.need(id("create", n, rule, f.Name), line, "%s: %s", n, ruleText(f.Field, rule))
			}
			if f.Unique {
				l.need(id("create", n, "unique", f.Name), line, "%s refuses a %s already used", n, f.Name)
			}
		}
		for _, f := range e.Fields {
			if f.Default != nil {
				l.need(id("create", n, "default", f.Name), at(e.Path, f.Line), "%s: %s starts as %s", n, f.Name, *f.Default)
			}
			if f.Type == "secret" {
				l.need(id("create", n, "secret", f.Name), at(e.Path, f.Line), "%s: %s is made by the app and stored hashed", n, f.Name)
			}
		}
		for _, link := range c.References {
			sent[link.Name] = true
			line := at(e.Path, link.Line)
			l.need(id("create", n, "saved", link.Name), here, "%s saves the %s sent", n, link.Name)
			l.need(id("create", n, "exists", link.Name), line, "%s refuses an unknown %s", n, link.Name)
			if link.Skippable {
				l.need(id("create", n, "omitted", link.Name), here, "%s lets %s be left out", n, link.Name)
			} else if !link.Optional {
				l.need(id("create", n, "required", link.Name), line, "%s requires %s", n, link.Name)
			}
		}
		if c.Password != "" {
			l.need(id("create", n, "short-password"), here, "%s refuses a short password", n)
			if e == m.SignIn {
				l.need(id("create", n, "password-works"), here, "%s: the new password signs in", n)
			}
		}
		for _, r := range e.Rules {
			if sent[r.Link.Name] {
				l.need(id("create", n, "rule", r.Name), at(e.Path, r.Line), "%s keeps %s", n, r.Name)
			}
		}
		if e.LogCreation {
			for _, logged := range e.Log {
				if sent[logged.Name] {
					l.need(id("create", n, "log", logged.Name), at(e.Path, e.CreationLine), "%s logs the new %s", n, logged.Name)
				}
			}
		}
	}

	for _, u := range m.Updates {
		e, n := u.Entity, u.Name
		first := at(u.Path, u.Grants[0].Line)
		for i, g := range u.Grants {
			if g.Self != nil {
				l.linkKeys(m, e, g.Self, n, at(u.Path, g.Self.Line), true,
					func(parts ...any) string { return id(append([]any{"update", n, i}, parts...)...) })
			} else if grantSelf(u) != nil && len(g.Checks) > 0 {
				l.need(id("update", n, i, "self-none"), at(u.Path, g.Line), "%s: this block cannot link records", n)
			}
		}
		if u.NeedsSignIn() {
			l.need(id("update", n, "signed-out"), first, "%s refuses a signed-out caller", n)
		}
		l.need(id("update", n, "missing"), first, "%s answers 404 for a missing %s", n, words(e.Name))
		for i, g := range u.Grants {
			here := at(u.Path, g.Line)
			for _, name := range g.Names {
				l.need(id("update", n, i, "may", name), here, "%s: block %d may change %s", n, i+1, name)
			}
			if len(g.Checks) > 0 && len(g.Names) < len(everyName(e)) {
				l.need(id("update", n, i, "limited"), here, "%s: block %d may change nothing else", n, i+1)
			}
			for j, check := range g.Checks {
				l.need(id("update", n, i, "check", j), at(u.Path, check.Line), "%s: this check's message is shown", n)
			}
		}
		for _, name := range everyName(e) {
			if !u.Sends(name) {
				continue
			}
			if f := field(e, name); f != nil {
				line := at(e.Path, f.Line)
				if f.Optional {
					l.need(id("update", n, "clear", name), line, "%s can empty %s", n, name)
				} else {
					l.need(id("update", n, "required", name), line, "%s cannot empty %s", n, name)
				}
				for _, rule := range fieldRules(*f) {
					l.need(id("update", n, rule, name), line, "%s: %s", n, ruleText(*f, rule))
				}
				if f.Unique {
					l.need(id("update", n, "unique", name), line, "%s refuses a %s already used", n, name)
				}
			} else if r := reference(e, name); r != nil {
				line := at(e.Path, r.Line)
				l.need(id("update", n, "exists", name), line, "%s refuses an unknown %s", n, name)
				if r.Optional {
					l.need(id("update", n, "clear", name), line, "%s can empty %s", n, name)
				} else {
					l.need(id("update", n, "required", name), line, "%s cannot empty %s", n, name)
				}
			}
		}
		for _, r := range e.Rules {
			if u.Sends(r.Link.Name) || u.Sends(r.Shared.Name) {
				l.need(id("update", n, "rule", r.Name), at(e.Path, r.Line), "%s keeps %s", n, r.Name)
			}
		}
	}

	for _, d := range m.Deletes {
		e, n := d.Entity, d.Name
		here := at(d.Path, d.Line)
		l.need(id("delete", n, "works"), here, "%s deletes the %s", n, words(e.Name))
		l.need(id("delete", n, "missing"), here, "%s answers 404 for a missing %s", n, words(e.Name))
		if d.NeedsSignIn() {
			l.need(id("delete", n, "signed-out"), here, "%s refuses a signed-out caller", n)
		}
		for i, check := range d.Checks {
			l.need(id("delete", n, "check", i), at(d.Path, check.Line), "%s: this check refuses with its message", n)
		}
		if e.LogDeletion {
			l.need(id("delete", n, "log"), at(e.Path, e.DeletionLine), "%s logs the deletion", n)
		}
		for _, gone := range removed(m, e) {
			for _, child := range m.Entities {
				for _, r := range child.References {
					if r.Target != gone.Name {
						continue
					}
					what := map[string]string{"block": "is refused while", "delete": "also removes", "unlink": "empties the link of"}[r.OnDelete]
					l.need(id("delete", n, "child", child.Name, r.Name), at(child.Path, r.Line),
						"%s %s an entity.%s points at entity.%s", n, what, child.Name, gone.Name)
				}
			}
		}
	}

	for _, list := range m.Lists {
		n := list.Name
		here := at(list.Path, list.Line)
		if list.Named {
			l.need(id("list", n, "named"), here, "%s needs the caller to name one", n)
		}
		for i, check := range list.Checks {
			l.need(id("list", n, "check", i), at(list.Path, check.Line), "%s: this check refuses with its message", n)
			if _, ok := otherValue(check); ok {
				l.need(id("list", n, "wrong", i), at(list.Path, check.Line), "%s: the wrong %s is refused", n, check.Member.Field)
			}
			for j := range check.Or {
				l.need(id("list", n, "or", i, j+1), at(list.Path, check.Line), "%s: each side of \"or\" passes", n)
			}
		}
		or := func(line int) string {
			if line == 0 {
				return here
			}
			return at(list.Path, line)
		}
		for i, f := range list.Filters {
			where := at(list.Path, f.Line)
			l.need(id("list", n, "each", i), where, "%s leaves out what fails this check", n)
			if _, ok := otherValue(f); ok {
				l.need(id("list", n, "each-wrong", i), where, "%s leaves out the wrong %s", n, f.Member.Field)
			}
			for j := range f.Or {
				l.need(id("list", n, "each-or", i, j+1), where, "%s: each side of \"or\" lists it", n)
			}
		}
		l.need(id("list", n, "mine"), here, "%s lists only the caller's records", n)
		l.need(id("list", n, "signed-out"), here, "%s refuses a signed-out caller", n)
		order := "newest first"
		if f := list.OrderBy; f != nil {
			order = "by " + f.Name + map[bool]string{true: " descending", false: " ascending"}[list.Descending]
		}
		l.need(id("list", n, "order"), or(list.OrderLine), "%s sorts %s", n, order)
		l.need(id("list", n, "most"), or(list.LimitLine), "%s allows %d a page at most", n, list.Max)
		l.need(id("list", n, "default"), or(list.LimitLine), "%s gives %d a page unless asked", n, list.Default)
		if list.Cursor {
			l.need(id("list", n, "cursor"), or(list.CursorLine), "%s pages follow on from the cursor", n)
		}
	}

	for _, r := range m.Reactions {
		n, watched := r.Name, r.Watch.Name()
		here := at(r.Path, r.Line)
		for _, v := range r.Values {
			l.need(id("when", n, "value", v.Name()), at(r.Path, v.Line), "%s writes the new %s's %s", n, words(r.Create.Name), v.Name())
		}
		for j, compare := range r.Compares {
			l.need(id("when", n, "compare", j), at(r.Path, compare.Line), "%s does nothing when this check fails", n)
		}
		if slices.ContainsFunc(m.Creates, func(c *model.Create) bool { return c.Entity == r.On && sends(c, watched) }) {
			l.need(id("when", n, "on-create"), here, "%s runs when %s is set on create", n, watched)
		}
		if slices.ContainsFunc(m.Updates, func(u *model.Update) bool { return u.Entity == r.On && u.Sends(watched) }) {
			l.need(id("when", n, "on-update"), here, "%s runs when %s is changed", n, watched)
			l.need(id("when", n, "unchanged"), here, "%s ignores %s being sent again", n, watched)
		} else if !slices.ContainsFunc(m.Creates, func(c *model.Create) bool { return c.Entity == r.On && sends(c, watched) }) {
			l.need(id("when", n, "never"), here, "%s runs at all", n)
		}
	}

	l.pairings(m)
	l.singles(m)
	l.rosters(m)
	l.enrolments(m)
	l.keeps(m)
	l.unused(m, entity)
	return l
}

// unused catches lines that no scenario ever reaches.
func (l *ledger) unused(m *model.Model, entity map[string]*model.Entity) {
	written := map[string]bool{} // entity.name
	for _, c := range m.Creates {
		for _, f := range c.Fields {
			written[c.Entity.Name+"."+f.Name] = true
		}
		for _, r := range c.References {
			written[c.Entity.Name+"."+r.Name] = true
		}
		for _, o := range c.Own {
			written[c.Entity.Name+"."+o.Name] = true
		}
		for _, b := range c.Back {
			written[m.SignIn.Name+"."+b.Reference.Name] = true
		}
	}
	for _, e := range m.Enrolments {
		written[m.SignIn.Name+"."+e.Link.Name] = true
		written[m.SignIn.Name+"."+e.Field.Name] = true
	}
	for _, u := range m.Updates {
		for _, name := range everyName(u.Entity) {
			if u.Sends(name) {
				written[u.Entity.Name+"."+name] = true
			}
		}
	}
	for _, r := range m.Reactions {
		for _, v := range r.Values {
			written[r.Create.Name+"."+v.Name()] = true
		}
	}
	// The app writes a secret itself, whenever it makes the record.
	made := func(e *model.Entity) {
		for _, f := range e.Fields {
			if f.Type == "secret" {
				written[e.Name+"."+f.Name] = true
			}
		}
	}
	for _, c := range m.Creates {
		made(c.Entity)
	}
	for _, r := range m.Reactions {
		made(r.Create)
	}
	for _, e := range m.Entities {
		for _, f := range e.Fields {
			if !written[e.Name+"."+f.Name] && f.Default == nil {
				l.never(id("unused", e.Name, f.Name), at(e.Path, f.Line), "no scenario writes entity.%s.%s", e.Name, f.Name)
			}
		}
		for _, r := range e.References {
			if !written[e.Name+"."+r.Name] {
				l.never(id("unused", e.Name, r.Name), at(e.Path, r.Line), "no scenario writes entity.%s.%s", e.Name, r.Name)
			}
		}
		for _, r := range e.References {
			deletable := slices.ContainsFunc(m.Deletes, func(d *model.Delete) bool {
				return slices.ContainsFunc(removed(m, d.Entity), func(x *model.Entity) bool { return x.Name == r.Target })
			})
			if r.OnDelete != "block" && !deletable {
				l.never(id("unused", e.Name, r.Name, "on-delete"), at(e.Path, r.Line),
					"entity.%s.%s says what deleting does, but nothing deletes", e.Name, r.Name)
			}
		}
		for _, r := range e.Rules {
			if !written[e.Name+"."+r.Link.Name] && !written[e.Name+"."+r.Shared.Name] {
				l.never(id("unused", e.Name, r.Name), at(e.Path, r.Line), "no scenario can break %s", r.Name)
			}
		}
		for _, logged := range e.Log {
			// Links to the same kind are listed on their own, unless a request sends one.
			if logged.Pair != nil || logged.Link != nil && logged.Link.Target == e.Name &&
				!slices.ContainsFunc(m.Updates, func(u *model.Update) bool { return u.Entity == e && u.Sends(logged.Name) }) {
				continue
			}
			// A request that sets it has its own entry.
			if e == m.SignIn && setsField(m, logged.Name) &&
				!slices.ContainsFunc(m.Updates, func(u *model.Update) bool { return u.Entity == e && u.Sends(logged.Name) }) {
				continue
			}
			record := l.need
			if !slices.ContainsFunc(m.Updates, func(u *model.Update) bool { return u.Entity == e && u.Sends(logged.Name) }) {
				record = l.never
			}
			record(id("log", e.Name, logged.Name), at(e.Path, e.UpdatesLine), "changes to %s are logged", logged.Name)
		}
		if e.LogDeletion && !slices.ContainsFunc(m.Deletes, func(d *model.Delete) bool { return d.Entity == e }) {
			l.never(id("unused", e.Name, "log-deletion"), at(e.Path, e.DeletionLine), "no scenario deletes entity.%s", e.Name)
		}
		if e.LogCreation && !slices.ContainsFunc(m.Creates, func(c *model.Create) bool { return c.Entity == e }) {
			l.never(id("unused", e.Name, "log-creation"), at(e.Path, e.CreationLine), "no scenario creates entity.%s", e.Name)
		}
	}
	for _, link := range m.ManyToMany {
		if slices.ContainsFunc(m.Pairings, func(p *model.Pairing) bool { return p.Pair.A == link.A && p.Pair.B == link.B }) {
			continue
		}
		if slices.ContainsFunc(m.Creates, func(c *model.Create) bool {
			return slices.ContainsFunc(c.Joins, func(j model.Join) bool { return j.Pair.A == link.A && j.Pair.B == link.B })
		}) {
			continue
		}
		l.never(id("unused", link.A, link.B), link.A+".entity.vf", "entity.%s and entity.%s have many of each other", link.A, link.B)
	}
}

// never records a line that no scenario reaches.
func (l *ledger) never(key, where, format string, args ...any) {
	l.need(key, where, format, args...)
	l.why[key] = "no scenario reaches this line"
}

// pairings lists what each link request promises.
func (l *ledger) pairings(m *model.Model) {
	for _, p := range m.Pairings {
		n, here := p.Name, at(p.Path, p.Line)
		key := func(parts ...any) string { return id(append([]any{"pair", n}, parts...)...) }
		l.need(key("works"), here, "%s pairs the two records", n)
		if len(sendable(p)) > 1 {
			l.need(key("changes"), here, "%s changes a pair already there", n)
		}
		l.need(key("signed-out"), here, "%s refuses a signed-out caller", n)
		l.need(key("required"), here, "%s needs its values sent", n)
		l.need(key("unknown"), here, "%s refuses a %s that does not exist", n, words(p.Member.Name))
		if p.Param && p.Field.Type == "enums" {
			l.need(key("bad"), here, "%s refuses an unknown %s", n, p.Field.Name)
		}
		for i, check := range p.Checks {
			where := at(p.Path, check.Line)
			l.need(key("check", i), where, "%s: this check refuses with its message", n)
			if c := check.Caller; c != nil {
				if _, ok := otherValue(c); ok {
					l.need(key("wrong", i), where, "%s: the wrong %s is refused", n, c.Member.Field)
				}
				for j := range c.Or {
					l.need(key("or", i, j+1), where, "%s: each side of \"or\" passes", n)
				}
			}
		}
	}
}

// singles lists what each "by id" request promises.
func (l *ledger) singles(m *model.Model) {
	for _, one := range m.Singles {
		n, here := one.Name, at(one.Path, one.Line)
		key := func(parts ...any) string { return id(append([]any{"one", n}, parts...)...) }
		l.need(key("works"), here, "%s returns the record", n)
		l.need(key("missing"), here, "%s refuses a record that does not exist", n)
		l.need(key("signed-out"), here, "%s refuses a signed-out caller", n)
		for i, c := range one.Checks {
			where := at(one.Path, c.Line)
			l.need(key("check", i), where, "%s: this check refuses with its message", n)
			if _, ok := otherValue(c); ok {
				l.need(key("wrong", i), where, "%s: the wrong %s is refused", n, c.Member.Field)
			}
			for j := range c.Or {
				l.need(key("or", i, j+1), where, "%s: each side of \"or\" passes", n)
			}
			if c.From != nil && !hasNobody(c) {
				l.need(key("other", i), where, "%s: passing for another %s is not enough", n, words(c.From.Target))
			}
		}
	}
}

// rosters lists what each list of members promises.
func (l *ledger) rosters(m *model.Model) {
	for _, one := range m.Rosters {
		n, here := one.Name, at(one.Path, one.Line)
		key := func(parts ...any) string { return id(append([]any{"members", n}, parts...)...) }
		l.need(key("works"), here, "%s lists the members with their %s", n, one.Field.Name)
		l.need(key("others"), here, "%s leaves out everyone else", n)
		l.need(key("order"), here, "%s lists the newest first", n)
		l.need(key("most"), here, "%s refuses too large a page", n)
		l.need(key("default"), here, "%s returns the usual page size", n)
		l.need(key("cursor"), here, "%s pages follow on from the cursor", n)
		l.need(key("signed-out"), here, "%s refuses a signed-out caller", n)
		for i, c := range one.Checks {
			where := at(one.Path, c.Line)
			l.need(key("check", i), where, "%s: this check refuses with its message", n)
			if _, ok := otherValue(c); ok {
				l.need(key("wrong", i), where, "%s: the wrong %s is refused", n, c.Member.Field)
			}
			for j := range c.Or {
				l.need(key("or", i, j+1), where, "%s: each side of \"or\" passes", n)
			}
		}
	}
}

// enrolments lists what each request that adds a person promises.
func (l *ledger) enrolments(m *model.Model) {
	for _, e := range m.Enrolments {
		n, here := e.Name, at(e.Path, e.Line)
		key := func(parts ...any) string { return id(append([]any{"enrol", n}, parts...)...) }
		l.need(key("works"), here, "%s adds the %s and sets the %s", n, words(m.SignIn.Name), e.Field.Name)
		l.need(key("signed-out"), here, "%s refuses a signed-out caller", n)
		if m.SignIn.LogsName(e.Field.Name) {
			l.need(key("log"), here, "%s logs the change to %s", n, e.Field.Name)
		}
		l.need(key("required"), here, "%s needs every value", n)
		l.need(key("unknown"), here, "%s refuses a %s that does not exist", n, words(m.SignIn.Name))
		if e.Param && e.Field.Type == "enums" {
			l.need(key("bad"), here, "%s refuses a value not allowed", n)
		}
		for i, c := range e.Checks {
			where := at(e.Path, c.Line)
			l.need(key("check", i), where, "%s: this check refuses with its message", n)
			if c.Same {
				l.need(key("changes"), where, "%s changes a %s already there", n, words(m.SignIn.Name))
			}
			if c.Caller != nil {
				for j := 1; j < len(c.Caller.Holds); j++ {
					l.need(key("or", i, j), where, "%s: each side of \"or\" passes", n)
				}
			}
		}
	}
}

// keeps lists what each rule about a last holder promises.
func (l *ledger) keeps(m *model.Model) {
	for _, k := range m.Keeps {
		where := at(k.Path, k.Line)
		key := func(parts ...any) string { return id(append([]any{"keeps", keepName(k)}, parts...)...) }
		l.need(key(), where, "%s cannot be broken", k.Name)
		for _, e := range m.Enrolments {
			if enrolCanLose(m, k, e) {
				l.need(key(e.Name), where, "%s refuses through %s", k.Name, e.Name)
				l.need(key(e.Name, "spare"), where, "%s allows %s while another remains", k.Name, e.Name)
			}
		}
	}
}

// setsField reports whether a request sets this field of the signed-in kind.
func setsField(m *model.Model, name string) bool {
	return slices.ContainsFunc(m.Creates, func(c *model.Create) bool {
		return slices.ContainsFunc(c.Sets, func(s model.SetValue) bool { return s.Field.Name == name })
	}) || slices.ContainsFunc(m.Enrolments, func(e *model.Enrolment) bool { return e.Field.Name == name })
}
