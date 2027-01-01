// Package model joins parsed entity files and checks them together.
package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"vof/internal/parser"
)

// Model is the whole project, ready for a code generator.
type Model struct {
	Entities   []*Entity    // sorted by name
	ManyToMany []ManyToMany // sorted by name
	Creates    []*Create    // added by AddScenarios
	Deletes    []*Delete    // added by AddScenarios
	Updates    []*Update    // added by AddScenarios
	Reactions  []*Reaction  // added by AddScenarios
	Lists      []*List      // added by AddScenarios
	Pairings   []*Pairing   // added by AddScenarios
	Enrolments []*Enrolment // added by AddScenarios
	Keeps      []*Keep      // rules the database keeps
	Selves     []ManyToMany // an entity's links to itself, as pairs
	Guards     []*Guard     // rules about links between records of one kind
	Singles    []*Single    // added by AddScenarios
	Rosters    []*Roster    // added by AddScenarios
	Warnings   []string     // risky but allowed, added by AddScenarios
	Shared     []Shared     // checks that scenarios use by name
	SignIn     *Entity      // the entity that authenticates, or nil
}

// Entity is one thing the project stores.
type Entity struct {
	Name       string
	Path       string // the .entity.vf file
	Plural     string
	Fields     []parser.Field
	References []Reference // foreign keys held by this entity
	SignIn     string      // field typed with the password, or empty
	Rules      []Rule
	Log        []Logged // fields whose values are kept

	LogCreation, LogDeletion bool

	// Where each was written, for reports.
	SignInLine, CreationLine, UpdatesLine, DeletionLine int
}

// Logs reports whether the entity keeps any history.
func (e *Entity) Logs() bool { return e.LogCreation || e.LogDeletion || len(e.Log) > 0 }

// Rule says the record behind Link shares the record's Shared link.
// For "assignee belongs to the entity.team": task.assignee's team is task.team.
type Rule struct {
	Name    string
	Message string
	Link    Reference // on this entity
	Shared  Reference // on this entity
	Theirs  Reference // on Link's target
	// Member is set for "has <field> in": Link's record must be paired
	// with the Shared record. Theirs is then unused.
	Member *Membership
	Line   int
}

// Reference points from one entity to another.
type Reference struct {
	Name     string // the target's name unless "with fieldname" says otherwise
	Target   string
	Optional bool
	OnDelete string // "block", "unlink" or "delete"
	// AtLeastOne means each target "has many" of this entity.
	AtLeastOne bool
	Line       int
}

// ManyToMany links two entities in both directions.
type ManyToMany struct {
	A, B         string         // A sorts before B
	NeedA, NeedB bool           // that side states "has many"
	Fields       []parser.Field // kept with each pair
	Path         string         // where Fields were stated
}

// Membership is a condition on a many-to-many pair.
type Membership struct {
	Nobody bool // passes when no member is paired that way
	Pair   ManyToMany
	Group  string // the side whose record is named
	Field  string
	Value  string // empty when any value will do
}

// Other is the side of the pair that is not the group.
func (s *Membership) Other() string {
	if s.Pair.A == s.Group {
		return s.Pair.B
	}
	return s.Pair.A
}

// Email addresses get this limit unless the file sets one.
const emailLimit = 254

// claim is one relationship sentence and where it was written.
type claim struct {
	parser.Relation
	at string
}

type pair struct{ from, to string }

type builder struct {
	keeps    []*Keep
	guards   []*Guard
	selves   map[string]ManyToMany
	entities map[string]*Entity
	plurals  map[string]string // plural name to entity name
	one      map[pair][]claim  // "from has one to", once per link name
	many     map[pair]claim    // "from has many to"
	links    map[pair]bool
	carried  map[pair]ManyToMany // keyed like links
	errs     []error
	warnings []string
}

// Build merges the files. It reports every problem it finds.
func Build(files []*parser.File) (*Model, []string, error) {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b *parser.File) int { return cmp.Compare(a.Path, b.Path) })

	b := &builder{
		entities: map[string]*Entity{},
		plurals:  map[string]string{},
		one:      map[pair][]claim{},
		many:     map[pair]claim{},
		links:    map[pair]bool{},
		carried:  map[pair]ManyToMany{},
		selves:   map[string]ManyToMany{},
	}
	b.addEntities(files)
	b.addRelations(files)
	b.resolve()
	b.addSignIn(files)
	if len(b.errs) == 0 {
		b.addRules(files)
		b.addLogs(files, slices.ContainsFunc(files, func(f *parser.File) bool { return f.SignIn != nil }))
	}

	if len(b.errs) > 0 {
		return nil, b.warnings, errors.Join(b.errs...)
	}
	shared, err := sharedChecks(files)
	if err != nil {
		return nil, b.warnings, err
	}
	out := b.model()
	out.Shared = shared
	return out, b.warnings, nil
}

func (b *builder) fail(at, format string, args ...any) {
	b.errs = append(b.errs, fmt.Errorf("%s: %s", at, fmt.Sprintf(format, args...)))
}

func (b *builder) addEntities(files []*parser.File) {
	seen := map[string]string{}
	for _, f := range files {
		if first, ok := seen[f.Entity]; ok {
			b.fail(f.Path, "entity.%s is already defined in %s", f.Entity, first)
			continue
		}
		seen[f.Entity] = f.Path

		e := &Entity{Name: f.Entity, Path: f.Path, Plural: cmp.Or(f.Plural, Plural(f.Entity))}
		b.entities[e.Name] = e
		if other, ok := b.plurals[e.Plural]; ok {
			b.fail(f.Path, "the plural %q is already used by entity.%s", e.Plural, other)
		}
		b.plurals[e.Plural] = e.Name

		names := map[string]bool{}
		for _, field := range f.Fields {
			at := fmt.Sprintf("%s:%d", f.Path, field.Line)
			if names[field.Name] {
				b.fail(at, "field %q is stated twice", field.Name)
				continue
			}
			names[field.Name] = true
			if len(field.BothWays) > 0 {
				b.fail(at, `"(both ways)" only works where an entity links to itself`)
			}
			b.checkLimits(at, &field)
			if field.Default != nil && field.Type == "enums" && !slices.Contains(field.Values, *field.Default) {
				b.fail(at, "the default %q is not one of the values of %q", *field.Default, field.Name)
			}
			e.Fields = append(e.Fields, field)
		}
	}
}

func (b *builder) checkLimits(at string, f *parser.Field) {
	if f.Type == "email" && f.AtMost == nil {
		limit := emailLimit
		f.AtMost = &limit
		if f.AtLeast != nil && *f.AtLeast > limit {
			b.fail(at, `"at least" is larger than the email limit of %d`, limit)
		}
	}
	if f.Unique && f.Type == "text" && f.AtMost == nil {
		b.fail(at, `unique field %q needs an "at most" limit`, f.Name)
	}
}

// lookup finds an entity by the name a sentence used.
func (b *builder) lookup(at, name string, plural bool) (string, bool) {
	if plural {
		if found, ok := b.plurals[name]; ok {
			return found, true
		}
		if _, ok := b.entities[name]; ok {
			b.fail(at, "write entity.%s here, not entity.%s", b.entities[name].Plural, name)
			return "", false
		}
		b.fail(at, "unknown entity.%s: add its .entity.vf file", name)
		return "", false
	}
	if _, ok := b.entities[name]; ok {
		return name, true
	}
	b.fail(at, "unknown entity.%s: add %s.entity.vf", name, name)
	return "", false
}

func (b *builder) addRelations(files []*parser.File) {
	for _, f := range files {
		for _, r := range f.Relations {
			at := fmt.Sprintf("%s:%d", f.Path, r.Line)
			target, ok := b.lookup(at, r.Target, r.Many)
			if !ok {
				continue
			}
			// The first record of its kind has nothing to link to.
			if target == f.Entity && !r.Optional {
				b.fail(at, `a link from entity.%s to itself must say "may have"`, f.Entity)
				continue
			}
			key := pair{f.Entity, target}
			if r.Many {
				if first, ok := b.many[key]; ok {
					b.fail(at, "this relationship is already stated at %s", first.at)
					continue
				}
				b.many[key] = claim{r, at}
				continue
			}
			r.Name = cmp.Or(r.Name, target)
			if r.OnDelete == "clear" && !r.Optional {
				b.fail(at, `cannot use "on delete clear": every %s must have its %s`, f.Entity, r.Name)
				continue
			}
			i := slices.IndexFunc(b.one[key], func(c claim) bool { return c.Name == r.Name })
			if i >= 0 {
				b.fail(at, "this relationship is already stated at %s", b.one[key][i].at)
				continue
			}
			b.one[key] = append(b.one[key], claim{r, at})
		}
	}
}

// onDelete turns the wording into what happens to the record holding a link.
var onDelete = map[string]string{"": "block", "block": "block", "remove": "delete", "clear": "unlink"}

// resolve turns the sentences into foreign keys and many-to-many links.
func (b *builder) resolve() {
	for _, key := range sortedPairs(b.one) {
		claims := b.one[key]
		c := claims[0]
		back := pair{key.to, key.from}
		// A link to itself may sit beside pairs of the same kind.
		self := key.from == key.to
		if other, ok := b.many[key]; ok && !self {
			b.fail(c.at, `contradicts "has many" at %s`, other.at)
			continue
		}
		if other, ok := b.one[back]; ok && !self {
			// Report the pair once, not from both sides.
			if key.from < key.to {
				b.fail(c.at, "one-to-one is not supported yet, see %s", other[0].at)
			}
			continue
		}
		from := b.entities[key.from]
		for _, c := range claims {
			from.References = append(from.References,
				Reference{Name: c.Name, Target: key.to, Optional: c.Optional,
					OnDelete: onDelete[c.OnDelete], Line: c.Line})
		}
	}

	for _, key := range sortedPairs(b.many) {
		c := b.many[key]
		back := pair{key.to, key.from}
		if key.from == key.to {
			b.carry(key, c, claim{})
			b.selves[key.from] = b.carried[key]
			delete(b.carried, key)
			continue
		}
		if other, ok := b.many[back]; ok {
			if key.from < key.to {
				b.links[key] = true
				b.carry(key, c, other)
			}
			continue
		}
		if len(c.With) > 0 {
			b.fail(c.at, `"with" needs both sides to say "many" of each other`)
		}
		if _, ok := b.one[back]; ok {
			continue // one-to-many, already added above
		}
		if _, ok := b.one[key]; ok {
			continue // contradiction, already reported
		}
		child := b.entities[key.to]
		child.References = append(child.References,
			Reference{Name: key.from, Target: key.from, Optional: true, OnDelete: "block", Line: c.Line})
		b.warnings = append(b.warnings, fmt.Sprintf(
			"%s: entity.%s does not mention entity.%s, so the link is optional",
			c.at, key.to, key.from))
	}

	b.requireMany()
	for _, e := range b.entities {
		b.checkNames(e)
	}
}

// carry keeps the values stated with one side of a many-to-many link.
func (b *builder) carry(key pair, first, second claim) {
	if len(first.With) > 0 && len(second.With) > 0 {
		b.fail(second.at, `state "with" on one side only, see %s`, first.at)
		return
	}
	said := first
	if len(second.With) > 0 {
		said = second
	}
	link := ManyToMany{A: key.from, B: key.to, Path: strings.TrimSuffix(said.at, fmt.Sprintf(":%d", said.Line))}
	seen := map[string]bool{key.from + "-id": true, key.to + "-id": true}
	if key.from == key.to {
		seen["other-"+key.from+"-id"] = true
	}
	for _, field := range said.With {
		at := fmt.Sprintf("%s:%d", link.Path, field.Line)
		if seen[field.Name] {
			b.fail(at, "%q is used twice", field.Name)
			continue
		}
		seen[field.Name] = true
		if field.Type == "secret" {
			b.fail(at, `a secret after "with" is not supported yet`)
		}
		if field.Unique {
			b.fail(at, `"unique" is not supported after "with" yet`)
		}
		if len(field.BothWays) > 0 && key.from != key.to {
			b.fail(at, `"(both ways)" only works where an entity links to itself`)
		}
		b.checkLimits(at, &field)
		if field.Default != nil && field.Type == "enums" && !slices.Contains(field.Values, *field.Default) {
			b.fail(at, "the default %q is not one of the values of %q", *field.Default, field.Name)
		}
		link.Fields = append(link.Fields, field)
	}
	if len(said.With) == 0 {
		link.Path = ""
	}
	b.carried[key] = link
}

// member checks "has <field> [value] in" between two entities.
func (b *builder) member(at, member, group, field, value string) (*Membership, bool) {
	key := pair{min(member, group), max(member, group)}
	link, ok := b.carried[key]
	if !ok {
		b.fail(at, "entity.%s and entity.%s need \"many\" of each other", member, group)
		return nil, false
	}
	out := &Membership{Pair: link, Group: group, Field: field, Value: value}
	if err := out.valid(); err != nil {
		b.fail(at, "%v", err)
		return nil, false
	}
	return out, true
}

// valid makes sure the field exists and can hold the value.
func (s *Membership) valid() error {
	i := slices.IndexFunc(s.Pair.Fields, func(f parser.Field) bool { return f.Name == s.Field })
	if i < 0 {
		return fmt.Errorf("the link between entity.%s and entity.%s has no %q: add it after \"with\"", s.Pair.A, s.Pair.B, s.Field)
	}
	return fits(s.Pair.Fields[i], s.Value)
}

// fits reports whether a written value can be stored in a field.
func fits(f parser.Field, value string) error {
	switch {
	case value == "":
		return nil
	case f.Type == "enums" && !slices.Contains(f.Values, value):
		return fmt.Errorf("%q is not one of the values of %q", value, f.Name)
	case f.Type != "enums" && f.Type != "text":
		return fmt.Errorf("writing a %s value here is not supported yet", f.Type)
	case f.AtMost != nil && len([]rune(value)) > *f.AtMost, f.AtLeast != nil && len([]rune(value)) < *f.AtLeast:
		return fmt.Errorf("%q does not fit the limits of %q", value, f.Name)
	}
	return nil
}

// requireMany marks the links that "has many" says must not be empty.
func (b *builder) requireMany() {
	for _, key := range sortedPairs(b.many) {
		c := b.many[key]
		if key.from == key.to || c.Optional || b.links[key] || b.links[pair{key.to, key.from}] {
			continue
		}
		child := b.entities[key.to]
		var found []int
		for i := range child.References {
			if child.References[i].Target == key.from {
				found = append(found, i)
			}
		}
		if len(found) > 1 {
			b.fail(c.at, `"has many" cannot tell which link to entity.%s it means, so write "may have many"`, key.from)
		} else if len(found) == 1 {
			child.References[found[0]].AtLeastOne = true
		}
	}
}

// checkNames stops fields and links from sharing a name.
func (b *builder) checkNames(e *Entity) {
	used := map[string]bool{}
	for _, f := range e.Fields {
		used[f.Name] = true
	}
	for _, r := range e.References {
		if used[r.Name] || used[r.Name+"-id"] {
			b.fail("entity."+e.Name, "%q is used twice, so name a link with \"with fieldname\"", r.Name)
		}
		used[r.Name] = true
	}
}

func (b *builder) addSignIn(files []*parser.File) {
	first := ""
	for _, f := range files {
		if f.SignIn == nil {
			continue
		}
		at := fmt.Sprintf("%s:%d", f.Path, f.SignIn.Line)
		if first != "" {
			b.fail(at, "only one entity can authenticate yet, see %s", first)
			continue
		}
		first = at

		e := b.entities[f.Entity]
		i := slices.IndexFunc(e.Fields, func(x parser.Field) bool { return x.Name == f.SignIn.Field })
		switch {
		case i < 0:
			b.fail(at, "entity.%s has no field %q", e.Name, f.SignIn.Field)
		case !e.Fields[i].Unique || e.Fields[i].Optional:
			b.fail(at, "%q must be a unique field stated with \"has\"", f.SignIn.Field)
		case e.Fields[i].Type != "email" && e.Fields[i].Type != "text":
			b.fail(at, "%q must be text or email", f.SignIn.Field)
		}
		for _, x := range e.Fields {
			if x.Name == "password" || x.Name == "password-hash" {
				b.fail(at, "remove the field %q: sign-in adds the password itself", x.Name)
			}
		}
		e.SignIn, e.SignInLine = f.SignIn.Field, f.SignIn.Line
	}
}

// addRules runs after the links are known.
func (b *builder) addRules(files []*parser.File) {
	for _, f := range files {
		e := b.entities[f.Entity]
		names := map[string]bool{}
		for _, r := range f.Rules {
			at := fmt.Sprintf("%s:%d: %s ENTITY %s", f.Path, r.Line, strings.ToUpper(e.Name), r.Name)
			if names[r.Name] {
				b.fail(at, "the rule name is used twice")
				continue
			}
			names[r.Name] = true
			if r.Loops || r.Linked {
				b.guard(f.Path, at, e, r)
				continue
			}
			if r.Group != "" {
				b.keep(f.Path, at, e, r)
				continue
			}

			i := slices.IndexFunc(e.References, func(x Reference) bool { return x.Name == r.Link })
			if i < 0 {
				b.fail(at, "entity.%s has no link called %q", e.Name, r.Link)
				continue
			}
			rule := Rule{Name: r.Name, Message: r.Message, Link: e.References[i], Line: r.Line}
			target := b.entities[rule.Link.Target]
			if r.Field != "" {
				var found []Reference
				for _, x := range e.References {
					if x.Target == r.Other {
						found = append(found, x)
					}
				}
				if len(found) != 1 {
					b.fail(at, "entity.%s needs exactly one link to entity.%s", e.Name, r.Other)
					continue
				}
				rule.Shared = found[0]
				member, ok := b.member(at, rule.Link.Target, r.Other, r.Field, r.Value)
				if !ok {
					continue
				}
				rule.Member = member
				e.Rules = append(e.Rules, rule)
				continue
			}
			ok := true
			for _, side := range []struct {
				from *Entity
				out  *Reference
			}{{e, &rule.Shared}, {target, &rule.Theirs}} {
				var found []Reference
				for _, x := range side.from.References {
					if x.Target == r.Other {
						found = append(found, x)
					}
				}
				if len(found) != 1 {
					b.fail(at, "entity.%s needs exactly one link to entity.%s", side.from.Name, r.Other)
					ok = false
					break
				}
				*side.out = found[0]
			}
			if !ok {
				continue
			}
			if slices.ContainsFunc(e.Rules, func(x Rule) bool { return x.Link == rule.Link && x.Shared == rule.Shared }) {
				b.fail(at, "another rule already says this")
				continue
			}
			e.Rules = append(e.Rules, rule)
		}
	}
}

func (b *builder) model() *Model {
	m := &Model{Keeps: b.keeps, Guards: b.guards}
	for _, e := range b.entities {
		if e.SignIn != "" {
			m.SignIn = e
		}
		slices.SortFunc(e.References, func(x, y Reference) int { return cmp.Compare(x.Name, y.Name) })
		m.Entities = append(m.Entities, e)
	}
	slices.SortFunc(m.Entities, func(x, y *Entity) int { return cmp.Compare(x.Name, y.Name) })
	for _, e := range m.Entities {
		if pairs, ok := b.selves[e.Name]; ok {
			pairs.A, pairs.B = e.Name, e.Name
			m.Selves = append(m.Selves, pairs)
		}
	}
	for _, key := range sortedPairs(b.links) {
		link := b.carried[key]
		link.NeedA = !b.many[key].Optional
		link.NeedB = !b.many[pair{key.to, key.from}].Optional
		m.ManyToMany = append(m.ManyToMany, link)
	}
	return m
}

// sortedPairs gives a fixed order, so the same input gives the same output.
func sortedPairs[V any](m map[pair]V) []pair {
	keys := make([]pair, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b pair) int {
		return cmp.Or(strings.Compare(a.from, b.from), strings.Compare(a.to, b.to))
	})
	return keys
}
