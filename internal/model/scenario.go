package model

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"vof/internal/parser"
)

// Create is a scenario that stores a new record.
type Create struct {
	Name       string
	Path       string
	Line       int
	Entity     *Entity
	Fields     []Field // what the caller sends
	References []Link  // links the caller sends
	Password   string  // the caller's key for the password, or empty
	Checks     []*Check
	Own        []Own      // links on the new record, filled from the session
	Back       []Back     // links on the signed-in record, set afterwards
	Joins      []Join     // pairs made with the signed-in record, afterwards
	Sets       []SetValue // values set on the signed-in record, afterwards
	Self       *SelfJoin  // a pair with another record of the same kind
}

// Join pairs the new record with the signed-in one.
type Join struct {
	Pair ManyToMany
	With []parser.Set // the values stated for the pair
	Line int
}

// NeedsSignIn reports whether the request uses "current".
func (c *Create) NeedsSignIn() bool {
	// A logged creation records who did it.
	return c.Entity.LogCreation || len(c.Checks)+len(c.Own)+len(c.Back)+len(c.Joins)+len(c.Sets) > 0
}

// Field is an entity field as this request receives it.
type Field struct {
	parser.Field
	Key       string // empty when the caller uses the field name
	Skippable bool   // the caller may leave it out
}

// Link is a reference as this request receives it.
type Link struct {
	Reference
	Key       string
	Skippable bool
}

// Own sets a link of the new record to "current" something.
type Own struct {
	Reference
	// Through is the signed-in record's link to follow.
	// Nil means the signed-in record itself.
	Through *Reference
	Line    int
}

// Back points a link of the signed-in record at the new record.
type Back struct {
	Reference Reference
	Line      int
}

// Delete is a scenario that removes a record.
type Delete struct {
	Name   string
	Path   string
	Line   int
	Entity *Entity
	Checks []*Check
}

// NeedsSignIn reports whether the request uses "current".
func (d *Delete) NeedsSignIn() bool { return len(d.Checks) > 0 || d.Entity.LogDeletion }

// Update is a scenario that changes a record.
type Update struct {
	Name   string
	Path   string
	Entity *Entity
	Grants []*Grant // any one that passes is enough
}

// NeedsSignIn reports whether the request uses "current".
func (u *Update) NeedsSignIn() bool {
	if len(u.Entity.Log) > 0 {
		return true // the log records who did it
	}
	return slices.ContainsFunc(u.Grants, func(g *Grant) bool { return len(g.Checks) > 0 })
}

// Sends lists the fields and links that any grant lets a caller change.
func (u *Update) Sends(name string) bool {
	return slices.ContainsFunc(u.Grants, func(g *Grant) bool { return slices.Contains(g.Names, name) })
}

// Grant says which names may change when its checks pass.
type Grant struct {
	Label  string // the block's "(NAME)", or empty
	Checks []*Check
	Names  []string  // fields and links
	Line   int       // of its "update" line
	Self   *SelfJoin // lets the caller pair the record with another
}

// Check is one condition that must hold.
type Check struct {
	// The record form compares this link of the existing record with Mine.
	Record *Reference
	// Self means Record must point at the signed-in record itself.
	Self bool
	// The "has" form reads this link of the signed-in record.
	Mine   Reference
	Absent bool // fail when the link is already set
	// The "belongs to" form compares a sent link with Mine.
	Sent   *Link
	Theirs Reference // the sent record's link to the same entity
	// The "has <field> in" form: the caller must be paired with a named record.
	// From is the record's link that leads to the group, in "get ... by id".
	From   *Reference
	Member *Membership
	Or     []*Membership // any of these passes too
	Named  *Link         // the sent link that names the record, or nil for a list
	// Holds is a check on a value of signed-in records. Any one passes.
	Holds   []Hold
	Message []Part
	Line    int
}

// Part is a piece of a message: plain text, or a value to look up.
type Part struct {
	Param   string // the value the caller sends, in a link request
	Text    string
	Field   string     // set for a lookup
	Through *Reference // nil reads the signed-in record itself
}

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)
var currentValue = regexp.MustCompile(`^current entity\.([a-z0-9-]+)\.([a-z0-9-]+)$`)

// AddScenarios checks the scenarios against the entities and adds them.
func (m *Model) AddScenarios(scenarios []*parser.Scenario) error {
	scenarios = slices.Clone(scenarios)
	slices.SortFunc(scenarios, func(a, b *parser.Scenario) int { return cmp.Compare(a.Path, b.Path) })

	scenarios, errs := m.useShared(scenarios)
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	seen := map[string]string{} // entity to scenario path
	deleted := map[string]string{}
	updated := map[string]string{}
	listed := map[string]string{}
	paired := map[string]string{}
	names := map[string]string{}
	var whens []*parser.Scenario
	for _, s := range scenarios {
		fail := func(line int, format string, args ...any) {
			errs = append(errs, fmt.Errorf("%s:%d: %s", s.Path, line, fmt.Sprintf(format, args...)))
		}

		// A link and a value, with nothing created, changes a named record.
		if s.When == nil && s.Get == nil && len(s.Sets) > 0 && len(s.Links) == 1 &&
			len(s.Creates)+len(s.Deletes)+len(s.Updates) == 0 {
			if first, ok := names[s.Name]; ok {
				fail(s.Line, "the scenario name is already used by %s", first)
				continue
			}
			names[s.Name] = s.Path
			m.addEnrolment(s, fail)
			continue
		}
		if len(s.Sets) > 0 && len(s.Creates) != 1 {
			fail(s.Sets[0].Line, "\"update current ...\" only goes with \"create\" for now")
			continue
		}
		if s.When != nil {
			whens = append(whens, s)
			continue
		}
		if s.Get != nil {
			for _, block := range append([]*parser.Scenario{s}, s.Others...) {
				one := *block
				if len(s.Others) > 0 {
					one.Name = m.blockName(one, names)
				}
				if first, ok := names[one.Name]; ok {
					fail(one.Line, "the name %s is already used by %s", one.Name, first)
					continue
				}
				names[one.Name] = one.Path
				switch {
				case one.Get.ByID:
					m.addSingle(&one, listed, fail)
				case one.Get.Role != "":
					m.addRoster(&one, listed, fail)
				default:
					m.addList(&one, listed, fail)
				}
			}
			continue
		}
		if slices.ContainsFunc(s.Checks, func(c parser.Check) bool { return c.Each }) {
			fail(s.Line, "\"check each\" only filters a list")
			continue
		}

		// A link with nothing else is a request of its own.
		if len(s.Creates)+len(s.Deletes)+len(s.Updates) == 0 && len(s.Links) == 1 {
			if first, ok := names[s.Name]; ok {
				fail(s.Line, "the scenario name is already used by %s", first)
				continue
			}
			names[s.Name] = s.Path
			if s.Links[0].Left.Other || s.Links[0].Right.Other {
				fail(s.Links[0].Line, "linking \"other\" records goes with \"create\" or \"update\" for now")
				continue
			}
			m.addPairing(s, paired, fail)
			continue
		}
		if slices.ContainsFunc(s.Checks, func(c parser.Check) bool { return c.Subject != "" }) {
			fail(s.Line, "only a link request can check an entity the caller names, for now")
			continue
		}
		if len(s.Creates)+len(s.Deletes)+len(s.Updates) != 1 {
			fail(s.Line, "a scenario needs exactly one \"create\", \"update\" or \"delete\" line for now")
			continue
		}
		if first, ok := names[s.Name]; ok {
			fail(s.Line, "the scenario name is already used by %s", first)
			continue
		}
		names[s.Name] = s.Path
		if len(s.Updates) == 1 {
			m.addUpdate(s, updated, fail)
			continue
		}
		if len(s.Others) > 0 {
			fail(s.Others[0].Line, "only \"update\" can have several blocks in one file yet")
			continue
		}
		if len(s.Deletes) == 1 {
			m.addDelete(s, deleted, fail)
			continue
		}
		line := s.Creates[0]
		e := m.entity(line.Entity)
		if e == nil {
			fail(line.Line, "unknown entity.%s: add %s.entity.vf", line.Entity, line.Entity)
			continue
		}
		if first, ok := seen[e.Name]; ok {
			fail(line.Line, "only one create scenario per entity yet, see %s", first)
			continue
		}
		seen[e.Name] = s.Path

		c := &Create{Name: s.Name, Path: s.Path, Line: line.Line, Entity: e}
		createFail := func(format string, args ...any) { fail(line.Line, format, args...) }
		before := len(errs)
		m.links(s, c, fail)
		c.inputs(line, createFail)
		m.sets(s, c, fail)
		// Checks read the inputs, so those must be right first.
		if len(errs) == before {
			m.checks(s, c, nil, fail)
			m.guarded(s, c, fail)
			m.requiredLinks(c, createFail)
		}
		m.Creates = append(m.Creates, c)
	}

	// "when" files come last, because they depend on the requests.
	paths := map[string]string{}
	for _, s := range whens {
		fail := func(line int, format string, args ...any) {
			errs = append(errs, fmt.Errorf("%s:%d: %s", s.Path, line, fmt.Sprintf(format, args...)))
		}
		if first, ok := names[s.Name]; ok {
			fail(s.Line, "the scenario name is already used by %s", first)
			continue
		}
		names[s.Name], paths[s.Name] = s.Path, s.Path
		m.addReaction(s, fail)
	}
	m.chains(func(r *Reaction) {
		errs = append(errs, fmt.Errorf("%s: entity.%s sets off another \"when\" file, which is not supported yet",
			paths[r.Name], r.Create.Name))
	})
	m.unused()
	errs = append(errs, m.unheard()...)
	return errors.Join(errs...)
}

func (m *Model) addDelete(s *parser.Scenario, deleted map[string]string, fail func(int, string, ...any)) {
	line := s.Deletes[0]
	e := m.entity(line.Entity)
	if e == nil {
		fail(line.Line, "unknown entity.%s: add %s.entity.vf", line.Entity, line.Entity)
		return
	}
	if first, ok := deleted[e.Name]; ok {
		fail(line.Line, "only one delete scenario per entity yet, see %s", first)
		return
	}
	deleted[e.Name] = s.Path
	if len(s.Links) > 0 {
		fail(s.Links[0].Line, "\"link\" cannot be used when deleting")
		return
	}
	for _, r := range m.emptied(e, map[string]bool{}) {
		fail(line.Line, "this could leave a %s with none, which is not checked yet", r)
	}

	d := &Delete{Name: s.Name, Path: s.Path, Line: line.Line, Entity: e}
	c := &Create{Entity: e}
	m.checks(s, c, e, fail)
	d.Checks = c.Checks
	if len(s.Checks) == 0 {
		m.Warnings = append(m.Warnings, fmt.Sprintf(
			"%s:%d: nothing is checked, so anyone can delete any %s", s.Path, line.Line, e.Name))
	}
	m.Deletes = append(m.Deletes, d)
}

func (m *Model) addUpdate(s *parser.Scenario, updated map[string]string, fail func(int, string, ...any)) {
	line := s.Updates[0]
	e := m.entity(line.Entity)
	if e == nil {
		fail(line.Line, "unknown entity.%s: add %s.entity.vf", line.Entity, line.Entity)
		return
	}
	if first, ok := updated[e.Name]; ok {
		fail(line.Line, "only one update scenario per entity yet, see %s", first)
		return
	}
	updated[e.Name] = s.Path

	var every []string
	for _, f := range e.Fields {
		if f.Type != "secret" {
			every = append(every, f.Name)
		}
	}
	for _, r := range e.References {
		every = append(every, r.Name)
	}

	u := &Update{Name: s.Name, Path: s.Path, Entity: e}
	for _, block := range append([]*parser.Scenario{s}, s.Others...) {
		other := func(l parser.LinkLine) bool { return l.Left.Other || l.Right.Other }
		if len(block.Updates) != 1 || len(block.Creates)+len(block.Deletes) > 0 || len(block.Links) > 1 ||
			len(block.Links) == 1 && !other(block.Links[0]) {
			fail(block.Line, "every block needs one \"update\" line and no other actions")
			return
		}
		line := block.Updates[0]
		if line.Entity != e.Name {
			fail(line.Line, "every block must update entity.%s", e.Name)
			return
		}
		g := &Grant{Label: block.Label, Names: line.With, Line: line.Line}
		if g.Names == nil {
			g.Names = every
		}
		for _, name := range g.Names {
			if !slices.Contains(every, name) {
				fail(line.Line, "entity.%s has no field or link called %q", e.Name, name)
			}
		}
		for _, l := range block.Links {
			join, err := m.selfJoin(e, l)
			switch {
			case err != nil:
				fail(l.Line, "%v", err)
				continue
			case !join.Optional:
				fail(l.Line, "an update may skip any value, so write \"new-%s?\"", join.Sets[0].Field)
				continue
			}
			if i := slices.IndexFunc(u.Grants, func(o *Grant) bool { return o.Self != nil }); i >= 0 && !u.Grants[i].Self.same(join) {
				fail(l.Line, "every block must write the same link line")
			}
			g.Self = join
		}
		c := &Create{Entity: e}
		m.checks(block, c, e, fail)
		g.Checks = c.Checks
		if len(block.Checks) == 0 {
			m.Warnings = append(m.Warnings, fmt.Sprintf(
				"%s:%d: nothing is checked, so anyone can update any %s", s.Path, line.Line, e.Name))
		}
		u.Grants = append(u.Grants, g)
	}

	for _, r := range e.References {
		if !u.Sends(r.Name) {
			continue
		}
		if r.AtLeastOne {
			fail(line.Line, "changing %q could leave a %s with none, which is not checked yet", r.Name, r.Target)
		}
		// Moving this record could break a rule held by another entity.
		for _, other := range m.Entities {
			for _, rule := range other.Rules {
				if rule.Link.Target == e.Name && rule.Theirs.Name == r.Name {
					fail(line.Line, "changing %q could break %s ENTITY %s, which is not checked yet",
						r.Name, strings.ToUpper(other.Name), rule.Name)
				}
			}
		}
	}
	m.Updates = append(m.Updates, u)
}

// emptied lists the "has many" sides that deleting e could leave empty.
func (m *Model) emptied(e *Entity, seen map[string]bool) []string {
	seen[e.Name] = true
	var out []string
	for _, r := range e.References {
		if r.AtLeastOne {
			out = append(out, r.Target)
		}
	}
	// Records removed along with this one can empty others too.
	for _, child := range m.Entities {
		for _, r := range child.References {
			if r.Target == e.Name && r.OnDelete == "delete" && !seen[child.Name] {
				for _, name := range m.emptied(child, seen) {
					if name != e.Name {
						out = append(out, name)
					}
				}
			}
		}
	}
	return out
}

func (m *Model) entity(name string) *Entity {
	i := slices.IndexFunc(m.Entities, func(e *Entity) bool { return e.Name == name })
	if i < 0 {
		return nil
	}
	return m.Entities[i]
}

// linksTo lists the references of e that point at target.
func linksTo(e *Entity, target string) []Reference {
	var out []Reference
	for _, r := range e.References {
		if r.Target == target {
			out = append(out, r)
		}
	}
	return out
}

// through finds how to reach "current entity.<name>" from the session.
// A nil reference means it is the signed-in record itself.
func (m *Model) through(name string) (*Reference, error) {
	me := m.SignIn
	switch {
	case me == nil:
		return nil, errors.New(`"current" needs an entity that authenticates`)
	case name == me.Name:
		return nil, nil
	case m.entity(name) == nil:
		return nil, fmt.Errorf("unknown entity.%s: add %s.entity.vf", name, name)
	}
	found := linksTo(me, name)
	if len(found) != 1 {
		return nil, fmt.Errorf("\"current entity.%s\" needs entity.%s to have exactly one link to it", name, me.Name)
	}
	return &found[0], nil
}

func signInName(m *Model) string {
	if m.SignIn == nil {
		return ""
	}
	return m.SignIn.Name
}

// links works out what each "link" line sets.
func (m *Model) links(s *parser.Scenario, c *Create, fail func(int, string, ...any)) {
	for _, l := range s.Links {
		if l.Left.Other || l.Right.Other {
			join, err := m.selfJoin(c.Entity, l)
			switch {
			case err != nil:
				fail(l.Line, "%v", err)
			case c.Self != nil:
				fail(l.Line, "only one link of this kind per scenario yet")
			}
			c.Self = join
			continue
		}
		if l.Left.Current == l.Right.Current {
			fail(l.Line, "\"link\" joins the new record with a \"current\" one for now")
			continue
		}
		fresh, current := l.Left, l.Right
		if l.Left.Current {
			fresh, current = l.Right, l.Left
		}
		path, err := m.through(current.Entity)
		if pair := m.pairing(fresh.Entity, current.Entity); pair != nil {
			switch {
			case m.SignIn == nil || current.Entity != m.SignIn.Name:
				fail(l.Line, "only \"current\" entity.%s can be linked this way yet", cmp.Or(signInName(m), "user"))
			case l.Via != "":
				fail(l.Line, "a many-to-many link has no \"via\"")
			default:
				if err := m.join(c, *pair, l); err != nil {
					fail(l.Line, "%v", err)
				}
			}
			continue
		}
		if err != nil {
			fail(l.Line, "%v", err)
			continue
		}
		if len(l.With) > 0 {
			fail(l.Line, "\"with\" only works on a many-to-many link")
			continue
		}

		// Either record may hold the link.
		type choice struct {
			ref  Reference
			back bool
		}
		var choices []choice
		if l.Via == "" || l.ViaEntity == fresh.Entity {
			for _, r := range linksTo(c.Entity, current.Entity) {
				choices = append(choices, choice{r, false})
			}
		}
		if path == nil && (l.Via == "" || l.ViaEntity == current.Entity) {
			for _, r := range linksTo(m.SignIn, fresh.Entity) {
				choices = append(choices, choice{r, true})
			}
		}
		if l.Via != "" {
			choices = slices.DeleteFunc(choices, func(x choice) bool { return x.ref.Name != l.Via })
		}
		switch {
		case len(choices) == 0:
			fail(l.Line, "no entity file links entity.%s and entity.%s this way", fresh.Entity, current.Entity)
		case len(choices) > 1:
			fail(l.Line, "several links fit, so pick one with \"via entity.%s.<link>\"", fresh.Entity)
		case choices[0].back:
			c.Back = append(c.Back, Back{choices[0].ref, l.Line})
		case slices.ContainsFunc(c.Own, func(o Own) bool { return o.Name == choices[0].ref.Name }):
			fail(l.Line, "this link is already set")
		default:
			c.Own = append(c.Own, Own{choices[0].ref, path, l.Line})
		}
	}
}

// inputs works out what the caller sends.
func (c *Create) inputs(line parser.CreateLine, fail func(string, ...any)) {
	e := c.Entity
	listed := map[string]parser.With{}
	for _, w := range line.With {
		item := strings.TrimPrefix(w.Item, "entity.")
		if _, ok := listed[item]; ok {
			fail("%s is listed twice", w.Item)
		}
		listed[item] = w
	}
	every := line.With == nil

	for _, f := range e.Fields {
		w, ok := listed[f.Name]
		delete(listed, f.Name)
		hasFallback := f.Optional || f.Default != nil
		switch {
		case f.Type == "secret":
			if ok {
				fail("the caller never sends %q: the app makes it", f.Name)
			}
		case every:
			c.Fields = append(c.Fields, Field{f, "", hasFallback})
		case ok:
			if w.Skippable && !hasFallback {
				fail("%q is required with no default, so it cannot have \"?\"", f.Name)
			}
			c.Fields = append(c.Fields, Field{f, w.Key, w.Skippable})
		case !hasFallback:
			fail("the required field %q is missing from \"with\"", f.Name)
		}
	}
	for _, r := range e.References {
		w, ok := listed[r.Name]
		delete(listed, r.Name)
		if slices.ContainsFunc(c.Own, func(o Own) bool { return o.Name == r.Name }) {
			if ok {
				fail("%q is set by \"link\", so the caller cannot send it", r.Name)
			}
			continue
		}
		switch {
		case every:
			c.References = append(c.References, Link{r, "", r.Optional})
		case ok:
			if w.Skippable && !r.Optional {
				fail("%q is required, so it cannot have \"?\"", r.Name)
			}
			c.References = append(c.References, Link{r, w.Key, w.Skippable})
		case !r.Optional:
			fail("the required link %q is missing from \"with\"", r.Name)
		}
	}
	if e.SignIn != "" {
		w, ok := listed["password"]
		if !ok && !every {
			fail(`"password" is missing from "with"`)
		}
		if w.Skippable {
			fail(`"password" cannot have "?"`)
		}
		c.Password = cmp.Or(w.Key, "password")
		delete(listed, "password")
	}

	for _, w := range line.With {
		if _, unknown := listed[strings.TrimPrefix(w.Item, "entity.")]; unknown {
			fail("entity.%s has no %q to set here", e.Name, w.Item)
		}
	}
	// Two inputs cannot share the name the caller sends. JSON ignores case.
	var sent []string
	for _, f := range c.Fields {
		sent = append(sent, cmp.Or(f.Key, camel(f.Name)))
	}
	for _, r := range c.References {
		sent = append(sent, cmp.Or(r.Key, camel(r.Name+"-id")))
	}
	if c.Password != "" {
		sent = append(sent, c.Password)
	}
	keys := map[string]bool{}
	for _, key := range sent {
		if keys[strings.ToLower(key)] {
			fail("the caller would send %q twice", key)
		}
		keys[strings.ToLower(key)] = true
	}
}

// camel turns first-name into firstName.
func camel(name string) string {
	words := strings.Split(name, "-")
	for i := 1; i < len(words); i++ {
		words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
	}
	return strings.Join(words, "")
}

// checks reads the "check" lines. "gone" is the deleted entity, or nil.
func (m *Model) checks(s *parser.Scenario, c *Create, gone *Entity, fail func(int, string, ...any)) {
	for _, check := range s.Checks {
		out := &Check{Absent: check.Absent, Line: check.Line}
		if m.holding(check) {
			if gone != nil {
				fail(check.Line, "a check on \"%s\" only works when creating, for now", check.Field)
				continue
			}
			if err := m.holdCheck(out, check, c); err != nil {
				fail(check.Line, "%v", err)
				continue
			}
			c.Checks = append(c.Checks, out)
			continue
		}
		if check.Field != "" {
			if gone != nil {
				fail(check.Line, "\"has %s in\" is not supported when updating or deleting yet", check.Field)
				continue
			}
			if err := m.memberCheck(out, check, c); err != nil {
				fail(check.Line, "%v", err)
				continue
			}
			c.Checks = append(c.Checks, out)
			continue
		}
		path, err := m.through(check.Target)
		if check.Record != "" && err == nil {
			if err = m.record(out, check, gone, path); err == nil {
				out.Message, err = m.message(check.Message)
			}
			if err != nil {
				fail(check.Line, "%v", err)
				continue
			}
			c.Checks = append(c.Checks, out)
			continue
		}
		switch {
		case err != nil:
			fail(check.Line, "%v", err)
			continue
		case check.Link == "" && (check.Current != m.SignIn.Name || path == nil):
			fail(check.Line, "a check reads a link such as \"current entity.%s has one ...\"", m.SignIn.Name)
			continue
		case path == nil:
			fail(check.Line, "\"belongs to\" needs a link, such as a team")
			continue
		}
		out.Mine = *path

		if check.Link != "" {
			i := slices.IndexFunc(c.References, func(l Link) bool { return l.Name == check.Link })
			if i < 0 {
				fail(check.Line, "the caller does not send a link named %q", check.Link)
				continue
			}
			theirs := linksTo(m.entity(c.References[i].Target), check.Target)
			if len(theirs) != 1 {
				fail(check.Line, "entity.%s needs exactly one link to entity.%s",
					c.References[i].Target, check.Target)
				continue
			}
			out.Sent, out.Theirs = &c.References[i], theirs[0]
		}

		if out.Message, err = m.message(check.Message); err != nil {
			fail(check.Line, "%v", err)
			continue
		}
		c.Checks = append(c.Checks, out)
	}
}

// pairing is the many-to-many link between two entities, or nil.
func (m *Model) pairing(a, b string) *ManyToMany {
	for _, link := range m.ManyToMany {
		if link.A == min(a, b) && link.B == max(a, b) {
			return &link
		}
	}
	return nil
}

// membership reads "current entity.user has role in entity.board".
func (m *Model) membership(check parser.Check) (*Membership, error) {
	switch {
	case check.Target == "":
		return nil, errors.New("checking a field of your own only works when creating, for now")
	case m.SignIn == nil:
		return nil, errors.New(`"current" needs an entity that authenticates`)
	case !check.Nobody && check.Current != m.SignIn.Name:
		return nil, fmt.Errorf("write \"current entity.%s has %s in ...\"", m.SignIn.Name, check.Field)
	}
	pair := m.pairing(check.Current, check.Target)
	if pair == nil {
		return nil, fmt.Errorf("entity.%s and entity.%s need \"many\" of each other", check.Current, check.Target)
	}
	out := &Membership{Pair: *pair, Group: check.Target, Field: check.Field, Value: check.Value, Nobody: check.Nobody}
	return out, out.valid()
}

// memberships reads a check and each "or" after it.
// They must all be about the same record.
func (m *Model) memberships(out *Check, check parser.Check) error {
	for i, c := range append([]parser.Check{check}, check.Or...) {
		if c.Target != check.Target {
			return fmt.Errorf("checks joined by \"or\" must all be in entity.%s", check.Target)
		}
		member, err := m.membership(c)
		if err != nil {
			return err
		}
		if i == 0 {
			out.Member = member
		} else {
			out.Or = append(out.Or, member)
		}
	}
	return nil
}

// Any lists the memberships a check accepts.
func (c *Check) Any() []*Membership {
	return append([]*Membership{c.Member}, c.Or...)
}

// memberCheck fills a membership check for a request that creates something.
func (m *Model) memberCheck(out *Check, check parser.Check, c *Create) error {
	if err := m.memberships(out, check); err != nil {
		return err
	}
	var named []int
	for i, l := range c.References {
		if l.Target == check.Target {
			named = append(named, i)
		}
	}
	if len(named) != 1 {
		return fmt.Errorf("list one link to entity.%s in \"with\", so the caller can name it", check.Target)
	}
	if l := c.References[named[0]]; l.Optional || l.Skippable {
		return fmt.Errorf("the link to entity.%s must be required for this check", check.Target)
	}
	out.Named = &c.References[named[0]]
	var err error
	out.Message, err = m.message(check.Message)
	return err
}

// join works out what "link ... with" sets on a new pair.
func (m *Model) join(c *Create, pair ManyToMany, l parser.LinkLine) error {
	given := map[string]bool{}
	for _, set := range l.With {
		if set.Param {
			return fmt.Errorf("new-%s only works in a file with just a link line", set.Field)
		}
		i := slices.IndexFunc(pair.Fields, func(f parser.Field) bool { return f.Name == set.Field })
		switch {
		case i < 0:
			return fmt.Errorf("the link between entity.%s and entity.%s has no %q", pair.A, pair.B, set.Field)
		case given[set.Field]:
			return fmt.Errorf("%q is set twice", set.Field)
		case set.Value == "":
			return fmt.Errorf("%q needs a value", set.Field)
		}
		if err := fits(pair.Fields[i], set.Value); err != nil {
			return err
		}
		given[set.Field] = true
	}
	for _, f := range pair.Fields {
		if !given[f.Name] && !f.Optional && f.Default == nil {
			return fmt.Errorf("add \"with %s\": it is required and has no default", f.Name)
		}
	}
	if len(c.Joins) > 0 {
		return errors.New("only one link of this kind per scenario yet")
	}
	c.Joins = append(c.Joins, Join{Pair: pair, With: l.With, Line: l.Line})
	return nil
}

// record fills a check of the form "entity.task belongs to current entity.user".
func (m *Model) record(out *Check, check parser.Check, gone *Entity, path *Reference) error {
	if gone == nil || gone.Name != check.Record {
		return fmt.Errorf("\"entity.%s belongs to\" only works when updating or deleting that entity", check.Record)
	}
	found := linksTo(gone, check.Target)
	if check.Via != "" {
		found = slices.DeleteFunc(found, func(r Reference) bool { return r.Name != check.Via })
	}
	switch {
	case len(found) == 0:
		return fmt.Errorf("entity.%s has no such link to entity.%s", gone.Name, check.Target)
	case len(found) > 1:
		return fmt.Errorf("several links fit, so pick one with \"via entity.%s.<link>\"", gone.Name)
	}
	out.Record = &found[0]
	if path == nil {
		out.Self = true
	} else {
		out.Mine = *path
	}
	return nil
}

// message splits text around its {current entity.x.field} parts.
func (m *Model) message(text string) ([]Part, error) {
	var parts []Part
	end := 0
	for _, at := range placeholder.FindAllStringSubmatchIndex(text, -1) {
		if at[0] > end {
			parts = append(parts, Part{Text: text[end:at[0]]})
		}
		end = at[1]
		found := currentValue.FindStringSubmatch(text[at[2]:at[3]])
		if found == nil {
			return nil, fmt.Errorf("write %s as {current entity.<name>.<field>}", text[at[0]:at[1]])
		}
		path, err := m.through(found[1])
		if err != nil {
			return nil, err
		}
		target := m.entity(found[1])
		if !slices.ContainsFunc(target.Fields, func(f parser.Field) bool { return f.Name == found[2] }) {
			return nil, fmt.Errorf("entity.%s has no field %q", found[1], found[2])
		}
		parts = append(parts, Part{Field: found[2], Through: path})
	}
	if end < len(text) {
		parts = append(parts, Part{Text: text[end:]})
	}
	return parts, nil
}

// guarded makes sure every "link" line has the check it depends on.
func (m *Model) guarded(s *parser.Scenario, c *Create, fail func(int, string, ...any)) {
	has := func(name string, absent bool) bool {
		return slices.ContainsFunc(c.Checks, func(x *Check) bool {
			return x.Sent == nil && x.Mine.Name == name && x.Absent == absent
		})
	}
	line := s.Line
	if len(s.Links) > 0 {
		line = s.Links[0].Line
	}
	for _, o := range c.Own {
		if t := o.Through; t != nil && t.Optional && !has(t.Name, false) {
			fail(line, "add \"check current entity.%s has one entity.%s\": it may have none",
				m.SignIn.Name, t.Target)
		}
	}
	for _, b := range c.Back {
		switch r := b.Reference; {
		case !r.Optional:
			fail(line, "every %s already has a %s, and moving is not decided yet", m.SignIn.Name, r.Name)
		case !has(r.Name, true):
			fail(line, "add \"check current entity.%s has no entity.%s\": moving is not decided yet",
				m.SignIn.Name, r.Target)
		}
	}
}

// requiredLinks makes sure a new record is not left empty under "has many".
func (m *Model) requiredLinks(c *Create, fail func(string, ...any)) {
	name := c.Entity.Name
	for _, child := range m.Entities {
		for _, r := range child.References {
			filled := child == m.SignIn &&
				slices.ContainsFunc(c.Back, func(b Back) bool { return b.Reference.Name == r.Name })
			if r.Target == name && r.AtLeastOne && !filled {
				fail("entity.%s has many entity.%s, so also link one here", name, child.Plural)
			}
		}
	}
	for _, link := range m.ManyToMany {
		joined := slices.ContainsFunc(c.Joins, func(j Join) bool { return j.Pair.A == link.A && j.Pair.B == link.B })
		if (link.A == name && link.NeedA && !joined) || (link.B == name && link.NeedB && !joined) {
			fail("entity.%s \"has many\" in a many-to-many link, which cannot be filled yet", name)
		}
	}
}
