package parser

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const scenarioSuffix = ".scenario.kh"

// Caller keys may use capitals, such as userName.
var keyPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)

// Scenario is one parsed scenario file: what one request does.
type Scenario struct {
	Path    string
	Name    string // taken from the file name
	Checks  []Check
	Creates []CreateLine
	Adds    []Add
	Message string // shown when a check fails
	Line    int
}

// Check reads: check current entity.a has no|one entity.b
type Check struct {
	Current, Target string
	Absent          bool // true for "no"
	Line            int
}

// CreateLine reads: create one entity.a [with ...]
type CreateLine struct {
	Entity string
	With   []With // nil means every field
	Line   int
}

// With is one input the caller sends.
type With struct {
	Item string // a field name, "password" or "entity.x"
	Key  string // the caller's name for it, empty when unchanged
}

// Add reads: add current entity.a to entity.b
type Add struct {
	Current, Target string
	Line            int
}

// ParseScenario reads one scenario file. It reports the first problem.
func ParseScenario(path, src string) (*Scenario, error) {
	name, ok := strings.CutSuffix(filepath.Base(path), scenarioSuffix)
	if !ok || !namePattern.MatchString(name) {
		return nil, fmt.Errorf("%s: file name must look like create-user%s", path, scenarioSuffix)
	}

	// A line starting with "with" belongs to the line above.
	var all [][]token
	for _, s := range sentences(src) {
		if s[0].text == "with" && len(all) > 0 {
			all[len(all)-1] = append(all[len(all)-1], s...)
			continue
		}
		all = append(all, s)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%s: the file is empty", path)
	}

	s := &Scenario{Path: path, Name: name, Line: all[0][0].line}
	for i, tokens := range all {
		p := &sentence{path: path, tokens: tokens}
		if err := p.step(s, i == 0); err != nil {
			return nil, err
		}
	}
	if len(s.Checks) > 0 && s.Message == "" {
		return nil, fmt.Errorf(`%s:%d: "check" needs an "otherwise fail with" line`, path, s.Checks[0].Line)
	}
	return s, nil
}

// step reads one line of a scenario.
func (p *sentence) step(s *Scenario, first bool) error {
	line := p.tokens[0].line
	if s.Message != "" {
		return p.fail(`"otherwise" must be the last line`)
	}
	if p.accept("otherwise") {
		return p.otherwise(s)
	}
	if p.accept("check") {
		if len(s.Creates)+len(s.Adds) > 0 {
			p.pos--
			return p.fail(`"check" goes before the actions`)
		}
		return p.check(s, line)
	}

	then := p.accept("then")
	switch {
	case then && first:
		p.pos--
		return p.fail(`the first line has no "then"`)
	case !then && !first:
		return p.fail(`expected "then"`)
	}

	switch {
	case p.accept("create"):
		return p.create(s, line)
	case p.accept("add"):
		return p.add(s, line)
	case p.peek() == "update" || p.peek() == "delete" || p.peek() == "remove":
		return p.fail("this action is not supported yet")
	}
	return p.fail(`expected "check", "create" or "add"`)
}

func (p *sentence) check(s *Scenario, line int) error {
	if len(s.Checks) > 0 {
		p.pos--
		return p.fail("only one check is supported so far")
	}
	if err := p.expect("current"); err != nil {
		return err
	}
	c := Check{Line: line}
	var err error
	if c.Current, err = p.entity(); err != nil {
		return err
	}
	if err := p.expect("has"); err != nil {
		return err
	}
	c.Absent = p.accept("no")
	if !c.Absent && !p.accept("one") {
		return p.fail(`expected "no" or "one"`)
	}
	if c.Target, err = p.entity(); err != nil {
		return err
	}
	s.Checks = append(s.Checks, c)
	return p.end()
}

func (p *sentence) create(s *Scenario, line int) error {
	if err := p.expect("one"); err != nil {
		return err
	}
	c := CreateLine{Line: line}
	var err error
	if c.Entity, err = p.entity(); err != nil {
		return err
	}
	if p.accept("with") {
		for {
			item := p.peek()
			if !namePattern.MatchString(strings.TrimPrefix(item, "entity.")) {
				return p.fail("expected a field name or entity.<name>")
			}
			p.pos++
			w := With{Item: item}
			if p.accept("=") {
				if !keyPattern.MatchString(p.peek()) {
					return p.fail("expected the name the caller sends")
				}
				w.Key = p.peek()
				p.pos++
			}
			c.With = append(c.With, w)
			if !p.accept(",") && !p.accept("and") {
				break
			}
		}
	}
	s.Creates = append(s.Creates, c)
	return p.end()
}

func (p *sentence) add(s *Scenario, line int) error {
	if err := p.expect("current"); err != nil {
		return err
	}
	a := Add{Line: line}
	var err error
	if a.Current, err = p.entity(); err != nil {
		return err
	}
	if err := p.expect("to"); err != nil {
		return err
	}
	p.accept("the")
	if a.Target, err = p.entity(); err != nil {
		return err
	}
	for _, c := range s.Creates {
		if c.Entity == a.Target {
			s.Adds = append(s.Adds, a)
			return p.end()
		}
	}
	p.pos--
	return p.fail("this is used before it is introduced")
}

func (p *sentence) otherwise(s *Scenario) error {
	if len(s.Checks) == 0 {
		p.pos--
		return p.fail(`"otherwise" needs a "check" line`)
	}
	for _, word := range []string{"fail", "with"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	text := p.peek()
	if len(text) < 3 || text[0] != '"' || text[len(text)-1] != '"' {
		return p.fail(`expected a message in "quotes"`)
	}
	s.Message = text[1 : len(text)-1]
	p.pos++
	return p.end()
}
