package model

import (
	"slices"

	"vof/internal/parser"
)

// A Guard is a rule about links between records of one kind.
// It refuses loops in one of them, or keeps linked records alike.
type Guard struct {
	Name, Path, Message string
	Line                int
	Entity              *Entity

	// For a loop: the link, or the pairs and the value that may not loop.
	Link  *Reference
	Pair  *ManyToMany
	Field string
	Value string

	// Same is the link every two linked records must share.
	Same *Reference
}

// SelfLinks are the links from an entity to its own kind.
func SelfLinks(e *Entity) []Reference { return linksTo(e, e.Name) }

// SelfPairs are the many links from an entity to its own kind, if any.
func (m *Model) SelfPairs(e *Entity) *ManyToMany {
	if i := slices.IndexFunc(m.Selves, func(p ManyToMany) bool { return p.A == e.Name }); i >= 0 {
		return &m.Selves[i]
	}
	return nil
}

// guard resolves "never loops" and "linked ... has the same".
func (b *builder) guard(path, at string, e *Entity, r parser.Rule) {
	g := &Guard{Name: r.Name, Path: path, Message: r.Message, Line: r.Line, Entity: e}
	pairs, hasPairs := b.selves[e.Name]
	pairs.A, pairs.B = e.Name, e.Name
	self := SelfLinks(e)

	if r.Linked {
		shared := linksTo(e, r.Other)
		switch {
		case r.Member != e.Name:
			b.fail(at, `only "linked entity.%s" works here yet`, e.Name)
			return
		case len(self) == 0 && !hasPairs:
			b.fail(at, "entity.%s has no link to itself", e.Name)
			return
		case r.Other == e.Name || len(shared) != 1:
			b.fail(at, "entity.%s needs exactly one link to entity.%s", e.Name, r.Other)
			return
		}
		g.Same = &shared[0]
	} else if i := slices.IndexFunc(self, func(x Reference) bool { return x.Name == r.Link }); i >= 0 && r.Value == "" {
		g.Link = &self[i]
	} else {
		j := slices.IndexFunc(pairs.Fields, func(f parser.Field) bool { return f.Name == r.Link })
		switch {
		case !hasPairs || j < 0:
			b.fail(at, "%q is not a link from entity.%s to itself", r.Link, e.Name)
			return
		case r.Value == "":
			b.fail(at, `say which value cannot loop, such as "check %s \"%s\" never loops"`,
				r.Link, first(pairs.Fields[j].Values))
			return
		case slices.Contains(pairs.Fields[j].BothWays, r.Value):
			b.fail(at, "%q works both ways, so it always loops", r.Value)
			return
		}
		if err := fits(pairs.Fields[j], r.Value); err != nil {
			b.fail(at, "%v", err)
			return
		}
		g.Pair, g.Field, g.Value = &pairs, r.Link, r.Value
	}
	if slices.ContainsFunc(b.guards, func(o *Guard) bool { return o.Entity == e && sameGuard(o, g) }) {
		b.fail(at, "another rule already says this")
		return
	}
	b.guards = append(b.guards, g)
}

func sameGuard(a, b *Guard) bool {
	switch {
	case a.Same != nil || b.Same != nil:
		return a.Same != nil && b.Same != nil && a.Same.Name == b.Same.Name
	case a.Link != nil || b.Link != nil:
		return a.Link != nil && b.Link != nil && a.Link.Name == b.Link.Name
	}
	return a.Field == b.Field && a.Value == b.Value
}

func first(values []string) string {
	if len(values) == 0 {
		return "value"
	}
	return values[0]
}
