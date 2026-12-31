package generate

import (
	"slices"
	"strconv"

	"vof/internal/model"
)

// holdName names a test after one way of passing.
func holdName(h model.Hold) string {
	if h.Nobody {
		return "No" + exported(h.Value) + "In" + exported(h.Among.Name)
	}
	return "As" + exported(h.Value)
}

// meetHolds gives people values so a check passes, or fails.
func (s *scene) meetHolds(c *model.Check, pass bool) bool {
	if pass {
		if h := c.Holds[s.choose[c]]; !h.Nobody {
			s.me.fields[ident(h.Field.Name)] = strconv.Quote(h.Value)
		}
		return true
	}
	for _, h := range c.Holds {
		if !h.Nobody {
			// A text value or another choice, so the caller doesn't have it.
			other := "x"
			if i := slices.IndexFunc(h.Field.Values, func(v string) bool { return v != h.Value }); i >= 0 {
				other = h.Field.Values[i]
			}
			s.me.fields[ident(h.Field.Name)] = strconv.Quote(other)
			continue
		}
		// "Nobody has it" fails once someone beside the caller does.
		group, decided := s.me.links[h.Among.Name]
		if !decided {
			group = s.new(h.Among.Target)
			s.me.links[h.Among.Name] = group
		}
		if group == nil {
			return false
		}
		mate := s.new(s.me.entity.Name)
		mate.links[h.Among.Name] = group
		mate.fields[ident(h.Field.Name)] = strconv.Quote(h.Value)
	}
	return true
}
