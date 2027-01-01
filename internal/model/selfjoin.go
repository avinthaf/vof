package model

import (
	"errors"
	"fmt"
	"slices"

	"vof/internal/parser"
)

// A SelfJoin is "link entity.a to other entity.a": the caller names the other one.
type SelfJoin struct {
	Pair ManyToMany
	// Reverse puts the other record first, as in "link other entity.a to entity.a".
	Reverse  bool
	Optional bool // the caller may leave the whole link out
	Sets     []parser.Set
	Line     int
}

func (j *SelfJoin) same(o *SelfJoin) bool {
	return j.Reverse == o.Reverse && slices.Equal(j.Sets, o.Sets)
}

// selfJoin checks a link from a request's record to another of its kind.
func (m *Model) selfJoin(e *Entity, l parser.LinkLine) (*SelfJoin, error) {
	switch {
	case l.Left.Other == l.Right.Other:
		return nil, errors.New(`write "other" on one side only`)
	case l.Left.Current || l.Right.Current || l.Left.Entity != e.Name || l.Right.Entity != e.Name:
		return nil, fmt.Errorf("write \"link entity.%s to other entity.%s\"", e.Name, e.Name)
	case l.Via != "":
		return nil, errors.New(`a many-to-many link has no "via"`)
	}
	pair := m.SelfPairs(e)
	if pair == nil {
		return nil, fmt.Errorf("add \"one entity.%s may have many entity.%s\" to %s.entity.vf", e.Name, e.Plural, e.Name)
	}
	join := &SelfJoin{Pair: *pair, Reverse: l.Left.Other, Optional: true, Sets: l.With, Line: l.Line}
	params := 0
	given := map[string]bool{}
	for _, set := range l.With {
		i := slices.IndexFunc(pair.Fields, func(f parser.Field) bool { return f.Name == set.Field })
		switch {
		case i < 0:
			return nil, fmt.Errorf("the link between two entity.%s has no %q", e.Name, set.Field)
		case given[set.Field]:
			return nil, fmt.Errorf("%q is set twice", set.Field)
		case pair.Fields[i].Type != "enums" && pair.Fields[i].Type != "text":
			return nil, errors.New("only a text or enum value works here yet")
		case !set.Param && set.Value == "":
			return nil, fmt.Errorf("%q needs a value", set.Field)
		}
		if err := fits(pair.Fields[i], set.Value); err != nil {
			return nil, err
		}
		given[set.Field] = true
		if set.Param {
			params++
		}
		if set.Param && !set.Skippable {
			join.Optional = false
		}
	}
	for _, f := range pair.Fields {
		if !given[f.Name] && !f.Optional && f.Default == nil {
			return nil, fmt.Errorf("add \"with %s new-%s\": it is required and has no default", f.Name, f.Name)
		}
	}
	return join, nil
}
