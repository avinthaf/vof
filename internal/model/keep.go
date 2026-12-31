package model

import (
	"slices"

	"vof/internal/parser"
)

// A Keep is a rule that a group never loses its last holder of a value.
// A group that has none yet is left alone.
type Keep struct {
	Name, Path, Message string
	Line                int
	Group, Member       *Entity
	Link                Reference // the member's link to the group
	Field               parser.Field
	Value               string
}

func (b *builder) keep(path, at string, e *Entity, r parser.Rule) {
	member := b.entities[r.Member]
	switch {
	case r.Group != e.Name:
		b.fail(at, "write this rule in %s.entity.vf", r.Group)
		return
	case member == nil:
		b.fail(at, "unknown entity.%s: add %s.entity.vf", r.Member, r.Member)
		return
	}
	links := linksTo(member, e.Name)
	i := slices.IndexFunc(member.Fields, func(f parser.Field) bool { return f.Name == r.Field })
	switch {
	case len(links) != 1:
		b.fail(at, "entity.%s needs exactly one link to entity.%s", member.Name, e.Name)
	case i < 0:
		b.fail(at, "entity.%s has no field %q", member.Name, r.Field)
	case member.Fields[i].Type != "enums" && member.Fields[i].Type != "text":
		b.fail(at, "only a text or enum value works here yet")
	case r.Value == "":
		b.fail(at, "%q needs a value", r.Field)
	default:
		if err := fits(member.Fields[i], r.Value); err != nil {
			b.fail(at, "%v", err)
			return
		}
		if slices.ContainsFunc(b.keeps, func(k *Keep) bool {
			return k.Member == member && k.Link.Name == links[0].Name && k.Field.Name == r.Field && k.Value == r.Value
		}) {
			b.fail(at, "another rule already says this")
			return
		}
		b.keeps = append(b.keeps, &Keep{Name: r.Name, Path: path, Message: r.Message, Line: r.Line,
			Group: e, Member: member, Link: links[0], Field: member.Fields[i], Value: r.Value})
	}
}
