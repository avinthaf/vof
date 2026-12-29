package parser

import (
	"fmt"
	"strings"
)

// When is a scenario that reacts to a change instead of a request.
//
//	when entity.a.x is set
//	check entity.a.y is [not] entity.a.z
//	then create entity.b with name = value, ...
//	otherwise do nothing
type When struct {
	Watch    Path
	Compares []Compare
	Entity   string // what gets created
	Values   []Assign
	Line     int
}

// Path is entity.a.x, or entity.a.link.field.
type Path struct {
	Entity string
	Names  []string
}

func (p Path) String() string { return "entity." + p.Entity + "." + strings.Join(p.Names, ".") }

// Compare is one "check" of a "when" file.
type Compare struct {
	Left, Right Path
	Not         bool
	Line        int
}

// Assign sets one value of the new record.
type Assign struct {
	Name string
	Text *string // the quoted form
	From Path    // used when Text is nil
	Line int
}

// ParsePath reads entity.a.x with at most one link in between.
func ParsePath(word string) (Path, bool) {
	rest, ok := strings.CutPrefix(word, "entity.")
	parts := strings.Split(rest, ".")
	if !ok || len(parts) < 2 || len(parts) > 3 {
		return Path{}, false
	}
	for _, part := range parts {
		if !namePattern.MatchString(part) {
			return Path{}, false
		}
	}
	return Path{Entity: parts[0], Names: parts[1:]}, true
}

func (p *sentence) dotted() (Path, error) {
	path, ok := ParsePath(p.peek())
	if !ok {
		return path, p.fail("expected entity.<name>.<field>")
	}
	p.pos++
	return path, nil
}

// parseWhen reads a whole "when" file.
func parseWhen(path, name string, all [][]token) (*Scenario, error) {
	w := &When{Line: all[0][0].line}
	otherwise, then := 0, false
	for i, tokens := range all {
		p := &sentence{path: path, tokens: tokens}
		var err error
		switch {
		case i == 0:
			err = p.watch(w)
		case otherwise > 0:
			err = p.fail(`"otherwise do nothing" must be last`)
		case p.accept("check"):
			if then {
				p.pos--
				err = p.fail(`"check" goes before the actions`)
			} else {
				err = p.compare(w)
			}
		case p.accept("then"):
			if then {
				err = p.fail("a \"when\" file creates one record for now")
			} else {
				then, err = true, p.reaction(w)
			}
		case p.accept("otherwise"):
			otherwise = tokens[0].line
			if !p.accept("do", "nothing") {
				err = p.fail(`expected "do nothing"`)
			} else {
				err = p.end()
			}
		default:
			err = p.fail(`expected "check", "then" or "otherwise do nothing"`)
		}
		if err != nil {
			return nil, err
		}
	}
	switch {
	case !then:
		return nil, fmt.Errorf("%s:%d: a \"when\" file needs a \"then create\" line", path, w.Line)
	case len(w.Compares) > 0 && otherwise == 0:
		return nil, fmt.Errorf("%s:%d: a \"check\" here needs \"otherwise do nothing\"", path, w.Compares[0].Line)
	case len(w.Compares) == 0 && otherwise > 0:
		return nil, fmt.Errorf("%s:%d: this \"otherwise\" has no \"check\"", path, otherwise)
	}
	return &Scenario{Path: path, Name: name, Line: w.Line, When: w}, nil
}

// watch reads: when entity.a.x is set
func (p *sentence) watch(w *When) error {
	p.pos++
	var err error
	if w.Watch, err = p.dotted(); err != nil {
		return err
	}
	if len(w.Watch.Names) != 1 {
		p.pos--
		return p.fail("watch a field or link of one entity, such as entity.task.assignee")
	}
	for _, word := range []string{"is", "set"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	return p.end()
}

func (p *sentence) compare(w *When) error {
	c := Compare{Line: p.tokens[0].line}
	var err error
	if c.Left, err = p.dotted(); err != nil {
		return err
	}
	if err := p.expect("is"); err != nil {
		return err
	}
	c.Not = p.accept("not")
	if c.Right, err = p.dotted(); err != nil {
		return err
	}
	w.Compares = append(w.Compares, c)
	return p.end()
}

// reaction reads: create [one] entity.b with <name> = <value>, ...
func (p *sentence) reaction(w *When) error {
	if err := p.expect("create"); err != nil {
		return err
	}
	p.accept("one")
	var err error
	if w.Entity, err = p.entity(); err != nil {
		return err
	}
	if err := p.expect("with"); err != nil {
		return err
	}
	for {
		a := Assign{Name: p.peek()}
		if !namePattern.MatchString(a.Name) {
			return p.fail("expected a field or link name")
		}
		a.Line = p.tokens[p.pos].line
		p.pos++
		if err := p.expect("="); err != nil {
			return err
		}
		if strings.HasPrefix(p.peek(), `"`) {
			text, ok := p.quoted()
			if !ok {
				return p.fail(`expected a value in "quotes"`)
			}
			a.Text = &text
		} else if a.From, err = p.dotted(); err != nil {
			return err
		}
		w.Values = append(w.Values, a)
		if !p.accept(",") && !p.newLine() {
			break
		}
	}
	return p.end()
}
