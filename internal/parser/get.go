package parser

import (
	"fmt"
	"slices"
	"strconv"
)

// Get is a scenario that lists records.
//
//	get entity.bs for current entity.user [via entity.b.<link>]
//	limit to page-size with default 20 and at most 100
//	starting after cursor
//	order by entity.b.<field> descending
type Get struct {
	Entity        string // as written, usually the plural
	ByID          bool   // "get entity.b by id" reads one record
	Role          string // "with <field> in": the records paired with a named one
	Owner         string // the entity whose records are listed
	Named         bool   // the caller names the owner, instead of "current"
	Via           string // which link to use, or empty
	Default, Max  int    // 0 means not stated
	Cursor        bool
	OrderBy       *Path
	Descending    bool
	Line, ViaLine int
	// Where each clause was written, or 0.
	LimitLine, CursorLine, OrderLine int
}

// parseGet reads a whole "get" file. A "(NAME)" line starts another request.
func parseGet(path, name string, all [][]token) (*Scenario, error) {
	var blocks []*Scenario
	var labels []string
	start := 0
	label := ""
	finish := func(end int) error {
		if start == end {
			if label != "" {
				return fmt.Errorf("%s: nothing follows the name %s", path, label)
			}
			return nil
		}
		s, err := getBlock(path, name, all[start:end])
		if err != nil {
			return err
		}
		s.Label = label
		blocks = append(blocks, s)
		return nil
	}
	for i, t := range all {
		if len(t) != 1 {
			continue
		}
		m := labelPattern.FindStringSubmatch(t[0].text)
		if m == nil {
			continue
		}
		if err := finish(i); err != nil {
			return nil, err
		}
		if slices.Contains(labels, m[1]) {
			return nil, fmt.Errorf("%s:%d: two blocks share the name %s", path, t[0].line, m[1])
		}
		labels, label, start = append(labels, m[1]), m[1], i+1
	}
	if err := finish(len(all)); err != nil {
		return nil, err
	}
	blocks[0].Others = blocks[1:]
	return blocks[0], nil
}

// getBlock reads one "get" sentence, its checks and their "otherwise" lines.
func getBlock(path, name string, all [][]token) (*Scenario, error) {
	// "check" lines come before "get", and "otherwise" lines last.
	s := &Scenario{Path: path, Name: name}
	var fails []failLine
	var tokens []token
	for _, t := range all {
		p := &sentence{path: path, tokens: t}
		m := namedPattern.FindStringSubmatch(p.peek())
		switch {
		case m == nil && len(fails) > 0:
			return nil, p.fail(`"otherwise" lines must be last`)
		case m == nil:
			tokens = append(tokens, t...)
		default:
			p.pos++
			label := m[2]
			if next := p.peek(); label == "" && len(next) > 2 && next[0] == '(' && next[len(next)-1] == ')' {
				label = next[1 : len(next)-1]
				p.pos++
			}
			var err error
			if m[1] == "otherwise" {
				err = p.otherwise(&fails, label, t[0].line)
			} else if len(tokens) > 0 {
				p.pos = 0
				err = p.fail(`"check" goes before "get"`)
			} else {
				err = p.check(s, label, t[0].line)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if err := pair(path, s.Checks, fails); err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%s:%d: a \"check\" needs a \"get\" line", path, all[0][0].line)
	}
	p := &sentence{path: path, tokens: tokens}
	g := &Get{Line: tokens[0].line}
	if err := p.get(g); err != nil {
		return nil, err
	}
	s.Line, s.Get = g.Line, g
	return s, nil
}

func (p *sentence) get(g *Get) error {
	if err := p.expect("get"); err != nil {
		return err
	}
	var err error
	if g.Entity, err = p.entity(); err != nil {
		return err
	}
	if p.accept("by", "id") {
		g.ByID = true
		return p.end()
	}
	switch {
	case p.accept("with"):
		g.Role, g.Named = p.peek(), true
		if !namePattern.MatchString(g.Role) {
			return p.fail("expected a field name")
		}
		p.pos++
		if err := p.expect("in"); err != nil {
			return err
		}
	case p.accept("for"):
		g.Named = !p.accept("current")
	default:
		return p.fail(`expected "for current entity.<name>", "for entity.<name>" or "with <field> in entity.<name>"`)
	}
	if g.Owner, err = p.entity(); err != nil {
		return err
	}
	if p.accept("via") {
		via, ok := ParsePath(p.peek())
		if !ok || len(via.Names) != 1 {
			return p.fail("expected entity.<name>.<link>")
		}
		g.Via, g.ViaLine = via.Names[0], p.tokens[p.pos].line
		p.pos++
	}

	seen := map[string]bool{}
	once := func(clause string) error {
		if seen[clause] {
			return p.fail(`"` + clause + `" is stated twice`)
		}
		seen[clause] = true
		return nil
	}
	for p.pos < len(p.tokens) {
		line := p.tokens[p.pos].line
		switch {
		case p.accept(","):
		case p.accept("limit", "to", "page-size"):
			if err = once("limit to"); err == nil {
				g.LimitLine, err = line, p.pageSize(g)
			}
		case p.accept("starting", "after", "cursor"):
			err = once("starting after cursor")
			g.Cursor, g.CursorLine = true, line
		case p.accept("order", "by"):
			if err = once("order by"); err == nil {
				g.OrderLine, err = line, p.order(g)
			}
		default:
			return p.fail(`expected "limit to page-size", "starting after cursor" or "order by"`)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pageSize reads: [with default <n>] [and at most <n>]
func (p *sentence) pageSize(g *Get) error {
	number := func() (int, error) {
		n, err := strconv.Atoi(p.peek())
		if err != nil || n < 1 {
			return 0, p.fail("expected a number above zero")
		}
		p.pos++
		return n, nil
	}
	var err error
	if p.accept("with", "default") {
		if g.Default, err = number(); err != nil {
			return err
		}
		if !p.accept("and") && !p.accept("with") {
			return nil
		}
	} else {
		p.accept("with")
	}
	if !p.accept("at", "most") {
		return p.fail(`expected "with default <number>" or "at most <number>"`)
	}
	g.Max, err = number()
	return err
}

func (p *sentence) order(g *Get) error {
	path, err := p.dotted()
	if err != nil {
		return err
	}
	g.OrderBy = &path
	switch {
	case p.accept("descending"):
		g.Descending = true
	case p.accept("ascending"):
	default:
		return p.fail(`expected "ascending" or "descending"`)
	}
	return nil
}
