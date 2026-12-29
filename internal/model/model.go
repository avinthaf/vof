// Package model joins parsed entity files and checks them together.
package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kahn/internal/parser"
)

// Model is the whole project, ready for a code generator.
type Model struct {
	Entities   []*Entity    // sorted by name
	ManyToMany []ManyToMany // sorted by name
	Creates    []*Create    // added by AddScenarios
	Deletes    []*Delete    // added by AddScenarios
	Updates    []*Update    // added by AddScenarios
	Warnings   []string     // risky but allowed, added by AddScenarios
	SignIn     *Entity      // the entity that authenticates, or nil
}

// Entity is one thing the project stores.
type Entity struct {
	Name       string
	Plural     string
	Fields     []parser.Field
	References []Reference // foreign keys held by this entity
	SignIn     string      // field typed with the password, or empty
	Rules      []Rule
}

// Rule says the record behind Link shares the record's Shared link.
// For "assignee belongs to the entity.team": task.assignee's team is task.team.
type Rule struct {
	Name    string
	Message string
	Link    Reference // on this entity
	Shared  Reference // on this entity
	Theirs  Reference // on Link's target
}

// Reference points from one entity to another.
type Reference struct {
	Name     string // the target's name unless "with fieldname" says otherwise
	Target   string
	Optional bool
	OnDelete string // "block", "unlink" or "delete"
	// AtLeastOne means each target "has many" of this entity.
	AtLeastOne bool
}

// ManyToMany links two entities in both directions.
type ManyToMany struct {
	A, B         string // A sorts before B
	NeedA, NeedB bool   // that side states "has many"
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
	entities map[string]*Entity
	plurals  map[string]string // plural name to entity name
	one      map[pair][]claim  // "from has one to", once per link name
	many     map[pair]claim    // "from has many to"
	links    map[pair]bool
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
	}
	b.addEntities(files)
	b.addRelations(files)
	b.resolve()
	b.addSignIn(files)
	b.addDeleteRules(files)
	if len(b.errs) == 0 {
		b.addRules(files)
	}

	if len(b.errs) > 0 {
		return nil, b.warnings, errors.Join(b.errs...)
	}
	return b.model(), b.warnings, nil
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

		e := &Entity{Name: f.Entity, Plural: cmp.Or(f.Plural, Plural(f.Entity))}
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
		b.fail(at, "unknown entity.%s: add its .entity.kh file", name)
		return "", false
	}
	if _, ok := b.entities[name]; ok {
		return name, true
	}
	b.fail(at, "unknown entity.%s: add %s.entity.kh", name, name)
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
			if target == f.Entity {
				b.fail(at, "an entity cannot relate to itself yet")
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
			i := slices.IndexFunc(b.one[key], func(c claim) bool { return c.Name == r.Name })
			if i >= 0 {
				b.fail(at, "this relationship is already stated at %s", b.one[key][i].at)
				continue
			}
			b.one[key] = append(b.one[key], claim{r, at})
		}
	}
}

// resolve turns the sentences into foreign keys and many-to-many links.
func (b *builder) resolve() {
	for _, key := range sortedPairs(b.one) {
		claims := b.one[key]
		c := claims[0]
		back := pair{key.to, key.from}
		if other, ok := b.many[key]; ok {
			b.fail(c.at, `contradicts "has many" at %s`, other.at)
			continue
		}
		if other, ok := b.one[back]; ok {
			// Report the pair once, not from both sides.
			if key.from < key.to {
				b.fail(c.at, "one-to-one is not supported yet, see %s", other[0].at)
			}
			continue
		}
		from := b.entities[key.from]
		for _, c := range claims {
			from.References = append(from.References,
				Reference{Name: c.Name, Target: key.to, Optional: c.Optional, OnDelete: "block"})
		}
	}

	for _, key := range sortedPairs(b.many) {
		c := b.many[key]
		back := pair{key.to, key.from}
		if _, ok := b.many[back]; ok {
			if key.from < key.to {
				b.links[key] = true
			}
			continue
		}
		if _, ok := b.one[back]; ok {
			continue // one-to-many, already added above
		}
		if _, ok := b.one[key]; ok {
			continue // contradiction, already reported
		}
		child := b.entities[key.to]
		child.References = append(child.References,
			Reference{Name: key.from, Target: key.from, Optional: true, OnDelete: "block"})
		b.warnings = append(b.warnings, fmt.Sprintf(
			"%s: entity.%s does not mention entity.%s, so the link is optional",
			c.at, key.to, key.from))
	}

	b.requireMany()
	for _, e := range b.entities {
		b.checkNames(e)
	}
}

// requireMany marks the links that "has many" says must not be empty.
func (b *builder) requireMany() {
	for _, key := range sortedPairs(b.many) {
		c := b.many[key]
		if c.Optional || b.links[key] || b.links[pair{key.to, key.from}] {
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
		e.SignIn = f.SignIn.Field
	}
}

func (b *builder) addDeleteRules(files []*parser.File) {
	seen := map[pair]string{}
	for _, f := range files {
		for _, d := range f.Deletes {
			at := fmt.Sprintf("%s:%d", f.Path, d.Line)
			target, ok := b.lookup(at, d.Target, true)
			if !ok {
				continue
			}
			key := pair{f.Entity, target}
			if first, ok := seen[key]; ok {
				b.fail(at, "a delete rule is already stated at %s", first)
				continue
			}
			seen[key] = at

			if b.links[key] || b.links[pair{target, f.Entity}] {
				if d.Action != "unlink" {
					b.fail(at, `many-to-many only removes links, so use "unlinks"`)
				}
				continue
			}

			child := b.entities[target]
			points := func(r Reference) bool { return r.Target == f.Entity }
			i := slices.IndexFunc(child.References, points)
			if i >= 0 && slices.ContainsFunc(child.References[i+1:], points) {
				b.fail(at, "several links point here, and delete rules cannot pick one yet")
				continue
			}
			if i < 0 {
				b.fail(at, "entity.%s has no %s that point to it", f.Entity, d.Target)
				continue
			}
			if d.Action == "unlink" && !child.References[i].Optional {
				b.fail(at, `cannot use "unlinks": every %s must have one %s`, target, f.Entity)
				continue
			}
			child.References[i].OnDelete = d.Action
		}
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

			i := slices.IndexFunc(e.References, func(x Reference) bool { return x.Name == r.Link })
			if i < 0 {
				b.fail(at, "entity.%s has no link called %q", e.Name, r.Link)
				continue
			}
			rule := Rule{Name: r.Name, Message: r.Message, Link: e.References[i]}
			target := b.entities[rule.Link.Target]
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
	m := &Model{}
	for _, e := range b.entities {
		if e.SignIn != "" {
			m.SignIn = e
		}
		slices.SortFunc(e.References, func(x, y Reference) int { return cmp.Compare(x.Name, y.Name) })
		m.Entities = append(m.Entities, e)
	}
	slices.SortFunc(m.Entities, func(x, y *Entity) int { return cmp.Compare(x.Name, y.Name) })
	for _, key := range sortedPairs(b.links) {
		m.ManyToMany = append(m.ManyToMany, ManyToMany{
			A: key.from, B: key.to,
			NeedA: !b.many[key].Optional,
			NeedB: !b.many[pair{key.to, key.from}].Optional,
		})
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
