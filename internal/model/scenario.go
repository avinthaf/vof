package model

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kahn/internal/parser"
)

// Create is a scenario that stores a new record.
type Create struct {
	Name       string
	Entity     *Entity
	Fields     []Field // what the caller sends
	References []Link  // links the caller sends
	Password   string  // the caller's key for the password, or empty
	Check      *Check
	Adds       []*Entity // the signed-in record gets linked through these
}

// NeedsSignIn reports whether the request uses "current".
func (c *Create) NeedsSignIn() bool { return c.Check != nil || len(c.Adds) > 0 }

// Field is an entity field with the name the caller uses.
type Field struct {
	parser.Field
	Key string // empty when the caller uses the field name
}

// Link is a reference with the name the caller uses.
type Link struct {
	Reference
	Key string
}

// Check tests a link of the signed-in record.
type Check struct {
	Target  string
	Absent  bool // fail when the link is already set
	Message string
}

// AddScenarios checks the scenarios against the entities and adds them.
func (m *Model) AddScenarios(scenarios []*parser.Scenario) error {
	scenarios = slices.Clone(scenarios)
	slices.SortFunc(scenarios, func(a, b *parser.Scenario) int { return cmp.Compare(a.Path, b.Path) })

	var errs []error
	seen := map[string]string{} // entity to scenario path
	names := map[string]string{}
	for _, s := range scenarios {
		fail := func(line int, format string, args ...any) {
			errs = append(errs, fmt.Errorf("%s:%d: %s", s.Path, line, fmt.Sprintf(format, args...)))
		}

		if len(s.Creates) != 1 {
			fail(s.Line, "a scenario needs exactly one \"create\" line for now")
			continue
		}
		line := s.Creates[0]
		e := m.entity(line.Entity)
		if e == nil {
			fail(line.Line, "unknown entity.%s: add %s.entity.kh", line.Entity, line.Entity)
			continue
		}
		if first, ok := names[s.Name]; ok {
			fail(s.Line, "the scenario name is already used by %s", first)
			continue
		}
		names[s.Name] = s.Path
		if first, ok := seen[e.Name]; ok {
			fail(line.Line, "only one create scenario per entity yet, see %s", first)
			continue
		}
		seen[e.Name] = s.Path

		c := &Create{Name: s.Name, Entity: e}
		c.inputs(line, func(format string, args ...any) { fail(line.Line, format, args...) })
		m.current(s, c, fail)
		m.requiredLinks(c, func(format string, args ...any) { fail(line.Line, format, args...) })
		m.Creates = append(m.Creates, c)
	}
	return errors.Join(errs...)
}

func (m *Model) entity(name string) *Entity {
	i := slices.IndexFunc(m.Entities, func(e *Entity) bool { return e.Name == name })
	if i < 0 {
		return nil
	}
	return m.Entities[i]
}

// inputs works out what the caller sends.
func (c *Create) inputs(line parser.CreateLine, fail func(string, ...any)) {
	e := c.Entity
	listed := map[string]string{} // item to caller key
	for _, w := range line.With {
		if _, ok := listed[w.Item]; ok {
			fail("%s is listed twice", w.Item)
		}
		listed[w.Item] = w.Key
	}
	every := line.With == nil

	for _, f := range e.Fields {
		key, ok := listed[f.Name]
		if ok || every {
			c.Fields = append(c.Fields, Field{f, key})
		} else if !f.Optional {
			fail("the required field %q is missing from \"with\"", f.Name)
		}
		delete(listed, f.Name)
	}
	for _, r := range e.References {
		item := "entity." + r.Target
		key, ok := listed[item]
		if ok || every {
			c.References = append(c.References, Link{r, key})
		} else if !r.Optional {
			fail("the required %s is missing from \"with\"", item)
		}
		delete(listed, item)
	}
	if e.SignIn != "" {
		key, ok := listed["password"]
		if !ok && !every {
			fail(`"password" is missing from "with"`)
		}
		c.Password = cmp.Or(key, "password")
		delete(listed, "password")
	}

	for _, w := range line.With {
		if _, unknown := listed[w.Item]; unknown {
			fail("entity.%s has no %q to set here", e.Name, w.Item)
		}
	}
	// Two inputs cannot share the name the caller sends. JSON ignores case.
	var sent []string
	for _, f := range c.Fields {
		sent = append(sent, cmp.Or(f.Key, camel(f.Name)))
	}
	for _, r := range c.References {
		sent = append(sent, cmp.Or(r.Key, camel(r.Target+"-id")))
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

// current checks the lines that use the signed-in record.
func (m *Model) current(s *parser.Scenario, c *Create, fail func(int, string, ...any)) {
	signedIn := func(line int, name string) *Entity {
		e := m.entity(name)
		switch {
		case e == nil:
			fail(line, "unknown entity.%s: add %s.entity.kh", name, name)
		case e.SignIn == "":
			fail(line, "entity.%s must authenticate before it can be \"current\"", name)
		default:
			return e
		}
		return nil
	}
	link := func(e *Entity, target string) (Reference, bool) {
		i := slices.IndexFunc(e.References, func(r Reference) bool { return r.Target == target })
		if i < 0 {
			return Reference{}, false
		}
		return e.References[i], true
	}

	for _, check := range s.Checks {
		e := signedIn(check.Line, check.Current)
		if e == nil {
			continue
		}
		if _, ok := link(e, check.Target); !ok {
			fail(check.Line, "a check can only read a link such as \"%s has one %s\"", e.Name, check.Target)
			continue
		}
		c.Check = &Check{check.Target, check.Absent, s.Message}
	}

	for _, add := range s.Adds {
		e := signedIn(add.Line, add.Current)
		if e == nil {
			continue
		}
		r, ok := link(e, add.Target)
		switch {
		case !ok:
			fail(add.Line, "\"add\" needs \"one entity.%s may have one entity.%s\"", e.Name, add.Target)
		case !r.Optional:
			fail(add.Line, "every %s already has a %s, and moving is not decided yet", e.Name, add.Target)
		case len(s.Checks) == 0 || !s.Checks[0].Absent || s.Checks[0].Target != add.Target:
			fail(add.Line, "\"add\" needs \"check current entity.%s has no entity.%s\": moving is not decided yet",
				e.Name, add.Target)
		case slices.Contains(c.Adds, e):
			fail(add.Line, "this is already added")
		default:
			c.Adds = append(c.Adds, e)
		}
	}
}

// requiredLinks makes sure a new record is not left empty under "has many".
func (m *Model) requiredLinks(c *Create, fail func(string, ...any)) {
	name := c.Entity.Name
	for _, child := range m.Entities {
		for _, r := range child.References {
			if r.Target == name && r.AtLeastOne && !slices.Contains(c.Adds, child) {
				fail("entity.%s has many entity.%s, so also add one here", name, child.Plural)
			}
		}
	}
	for _, link := range m.ManyToMany {
		if (link.A == name && link.NeedA) || (link.B == name && link.NeedB) {
			fail("entity.%s \"has many\" in a many-to-many link, which cannot be filled yet", name)
		}
	}
}
