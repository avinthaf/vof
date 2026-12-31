package model

import (
	"errors"
	"fmt"
	"slices"

	"vof/internal/parser"
)

// A Shared check is written once in an entity file and used by name.
type Shared struct {
	Path  string
	Check parser.Check
}

// sharedChecks gathers them. A name belongs to the whole project.
func sharedChecks(files []*parser.File) ([]Shared, error) {
	var out []Shared
	var errs []error
	for _, f := range files {
		for _, c := range f.Checks {
			if i := slices.IndexFunc(out, func(s Shared) bool { return s.Check.Name == c.Name }); i >= 0 {
				errs = append(errs, fmt.Errorf("%s:%d: %s is already defined at %s:%d",
					f.Path, c.Line, c.Name, out[i].Path, out[i].Check.Line))
				continue
			}
			out = append(out, Shared{f.Path, c})
		}
	}
	return out, errors.Join(errs...)
}

// useShared swaps each "check(NAME)" for the check of that name.
// The scenario keeps its own line and message. Unused ones are reported.
func (m *Model) useShared(scenarios []*parser.Scenario) ([]*parser.Scenario, []error) {
	var errs []error
	used := map[string]bool{}
	find := func(name string) int {
		return slices.IndexFunc(m.Shared, func(s Shared) bool { return s.Check.Name == name })
	}
	var expand func(s *parser.Scenario) *parser.Scenario
	expand = func(s *parser.Scenario) *parser.Scenario {
		out := *s
		out.Checks = slices.Clone(s.Checks)
		out.Others = slices.Clone(s.Others)
		for i, c := range out.Checks {
			at := fmt.Sprintf("%s:%d", s.Path, c.Line)
			found := find(c.Name)
			switch {
			case !c.Use && found >= 0:
				errs = append(errs, fmt.Errorf("%s: %s is a shared check, so write \"check(%s)\" alone", at, c.Name, c.Name))
			case c.Use && found < 0:
				errs = append(errs, fmt.Errorf("%s: there is no shared check called %s", at, c.Name))
			case c.Use:
				used[c.Name] = true
				one := m.Shared[found].Check
				one.Line, one.Message = c.Line, c.Message
				one.Each, one.Skip = c.Each, c.Skip
				one.Or = slices.Clone(one.Or)
				for j := range one.Or {
					one.Or[j].Line = c.Line
				}
				out.Checks[i] = one
			}
		}
		for i, other := range out.Others {
			out.Others[i] = expand(other)
		}
		return &out
	}
	out := make([]*parser.Scenario, len(scenarios))
	for i, s := range scenarios {
		out[i] = expand(s)
	}
	for _, s := range m.Shared {
		if !used[s.Check.Name] {
			m.Warnings = append(m.Warnings, fmt.Sprintf("%s:%d: no scenario uses %s, so it isn't checked or tested",
				s.Path, s.Check.Line, s.Check.Name))
		}
	}
	return out, errs
}
