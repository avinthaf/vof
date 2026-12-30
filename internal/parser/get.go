package parser

import "strconv"

// Get is a scenario that lists records.
//
//	get entity.bs for current entity.user [via entity.b.<link>]
//	limit to page-size with default 20 and at most 100
//	starting after cursor
//	order by entity.b.<field> descending
type Get struct {
	Entity        string // as written, usually the plural
	Owner         string // the "current" entity
	Via           string // which link to use, or empty
	Default, Max  int    // 0 means not stated
	Cursor        bool
	OrderBy       *Path
	Descending    bool
	Line, ViaLine int
	// Where each clause was written, or 0.
	LimitLine, CursorLine, OrderLine int
}

// parseGet reads a whole "get" file. It holds one sentence with optional clauses.
func parseGet(path, name string, all [][]token) (*Scenario, error) {
	var tokens []token
	for _, t := range all {
		tokens = append(tokens, t...)
	}
	p := &sentence{path: path, tokens: tokens}
	g := &Get{Line: tokens[0].line}
	if err := p.get(g); err != nil {
		return nil, err
	}
	return &Scenario{Path: path, Name: name, Line: g.Line, Get: g}, nil
}

func (p *sentence) get(g *Get) error {
	p.pos++ // "get"
	var err error
	if g.Entity, err = p.entity(); err != nil {
		return err
	}
	if !p.accept("for", "current") {
		return p.fail(`expected "for current entity.<name>"`)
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
