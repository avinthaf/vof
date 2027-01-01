package parser

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const scenarioSuffix = ".scenario.vf"

var (
	// Caller keys may use capitals, such as userName.
	keyPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)
	// "check" and "otherwise" may carry a name in brackets.
	labelPattern = regexp.MustCompile(`^\(([A-Za-z0-9_-]+)\)$`)
	namedPattern = regexp.MustCompile(`^(check|otherwise)(?:\(([A-Za-z0-9_-]+)\))?$`)
)

// Scenario is one parsed scenario file: what one request does.
type Scenario struct {
	Path    string
	Name    string // taken from the file name
	Checks  []Check
	Creates []CreateLine
	Links   []LinkLine
	Deletes []DeleteLine
	Updates []UpdateLine
	Sets    []SetLine
	Label   string      // from a "(NAME)" line above the block
	Others  []*Scenario // later blocks in the same file
	When    *When       // set for a "when" file, which has nothing else
	Get     *Get        // set for a "get" file, which has nothing else
	Line    int
}

// UpdateLine reads: update entity.a [with <name>, ...]
type UpdateLine struct {
	Entity string
	With   []string // nil means every field and link
	Line   int
}

// SetLine reads: update [current] entity.a.<field> to "value"|new-<field>
type SetLine struct {
	Entity, Field, Value string
	Current, Param       bool
	ParamName            string // what follows "new-"
	Line                 int
}

// DeleteLine reads: delete entity.a
type DeleteLine struct {
	Entity string
	Line   int
}

// Check is one of three forms:
//
//	check current entity.a has no|one entity.b
//	check current entity.a has <field> ["value"] in entity.b
//	check <link> belongs to current entity.b
//	check entity.a belongs to current entity.b [via entity.a.<link>]
type Check struct {
	Name    string // from check(NAME), or empty
	Current string // the "has" form only
	Link    string // a sent link that "belongs to" someone
	Record  string // an existing record that "belongs to" someone
	Via     string // which of the record's links to read
	Target  string
	Absent  bool    // true for "no"
	Field   string  // the membership form: what the caller must have
	Value   string  // empty when any value will do
	Nobody  bool    // "no entity.user has ...": nobody is paired that way
	Or      []Check // other membership checks, any of which passes instead
	// Subject is a record the caller names, as in "entity.user has no ...".
	Subject    string
	Free       bool   // "entity.a has no entity.<target>"
	Same       bool   // ... "or belongs to current entity.<target>"
	ParamName  string // what follows "new-" for that value
	TargetLink string // "belongs to entity.board.team" compares with this link
	Param      bool   // the value is new-<field>, which the caller sends
	Use        bool   // "check(NAME)" alone: the shared check of that name
	Each       bool   // "check each" filters a list
	Skip       bool   // its "otherwise skip it"
	Message    string // from the matching "otherwise"
	Line       int
}

// CreateLine reads: create one entity.a [with ...]
type CreateLine struct {
	Entity string
	With   []With // nil means every field
	Line   int
}

// With is one input the caller sends.
type With struct {
	Item      string // a field, a link, "password" or "entity.x"
	Key       string // the caller's name for it, empty when unchanged
	Skippable bool   // marked with "?"
}

// LinkLine reads: link [current] entity.a to [current] entity.b [via entity.a.name]
type LinkLine struct {
	Left, Right End
	ViaEntity   string
	Via         string // the link name, or empty
	With        []Set  // values kept with a many-to-many link
	Line        int
}

// Set reads: with <field> "value"
type Set struct {
	Field, Value string
	Param        bool // new-<field>: the caller sends the value
	Skippable    bool // new-<field>?: the caller may leave the link out
}

// End is one side of a link.
type End struct {
	Entity  string
	Current bool
	Other   bool // "other entity.a": another record of the same kind
}

type failLine struct {
	name, message string
	line          int
	skip          bool // "otherwise skip it"
}

// ParseScenario reads one scenario file. It reports the first problem.
func ParseScenario(path, src string) (*Scenario, error) {
	name, ok := strings.CutSuffix(filepath.Base(path), scenarioSuffix)
	if !ok || !namePattern.MatchString(name) {
		return nil, fmt.Errorf("%s: file name must look like create-user%s", path, scenarioSuffix)
	}

	all := statements(src)
	if len(all) == 0 {
		return nil, fmt.Errorf("%s: the file is empty", path)
	}

	if slices.ContainsFunc(all, func(t []token) bool { return t[0].text == "get" }) {
		return parseGet(path, name, all)
	}
	if all[0][0].text == "when" {
		return parseWhen(path, name, all)
	}

	// A "(NAME)" line on its own starts a new block.
	var blocks []*Scenario
	var fails []failLine
	var s *Scenario
	first := true
	finish := func() error {
		if s == nil {
			return nil
		}
		if first {
			return fmt.Errorf("%s:%d: nothing follows this name", path, s.Line)
		}
		return pair(path, s.Checks, fails)
	}
	for _, tokens := range all {
		label := ""
		if len(tokens) == 1 {
			if m := labelPattern.FindStringSubmatch(tokens[0].text); m != nil {
				label = m[1]
			}
		}
		if label != "" || s == nil {
			if err := finish(); err != nil {
				return nil, err
			}
			if slices.ContainsFunc(blocks, func(b *Scenario) bool { return label != "" && b.Label == label }) {
				return nil, fmt.Errorf("%s:%d: two blocks share the name %s", path, tokens[0].line, label)
			}
			s = &Scenario{Path: path, Name: name, Label: label, Line: tokens[0].line}
			blocks, fails, first = append(blocks, s), nil, true
			if label != "" {
				continue
			}
		}
		p := &sentence{path: path, tokens: tokens}
		if err := p.step(s, &fails, first); err != nil {
			return nil, err
		}
		first = false
	}
	if err := finish(); err != nil {
		return nil, err
	}
	blocks[0].Others = blocks[1:]
	return blocks[0], nil
}

// statements joins wrapped lines and splits indented statements.
func statements(src string) [][]token {
	var all [][]token
	for _, sentence := range sentences(src) {
		start := 0
		for i := 1; i < len(sentence); i++ {
			t := sentence[i]
			opens := t.text == "then" || namedPattern.MatchString(t.text)
			if opens && t.line > sentence[i-1].line {
				all = append(all, sentence[start:i])
				start = i
			}
		}
		// A line starting with "with" belongs to the line above.
		if sentence[start].text == "with" && len(all) > 0 {
			all[len(all)-1] = append(all[len(all)-1], sentence[start:]...)
			continue
		}
		all = append(all, sentence[start:])
	}
	return all
}

// pair gives each check its message. A name joins two lines that both
// carry it. The rest go together in the order written.
func pair(path string, checks []Check, fails []failLine) error {
	at := func(line int, message string) error {
		return fmt.Errorf("%s:%d: %s", path, line, message)
	}
	match := make([]int, len(checks))
	used := make([]bool, len(fails))
	for i, c := range checks {
		match[i] = -1
		if c.Name == "" {
			continue
		}
		if slices.ContainsFunc(checks[:i], func(o Check) bool { return o.Name == c.Name }) {
			return at(c.Line, "two checks share the name "+c.Name)
		}
		if j := slices.IndexFunc(fails, func(f failLine) bool { return f.name == c.Name }); j >= 0 {
			match[i], used[j] = j, true
		}
	}

	next := 0
	for i := range checks {
		c := &checks[i]
		j := match[i]
		if j < 0 {
			for next < len(fails) && used[next] {
				next++
			}
			// Two different names never pair, so a typo is caught.
			if next == len(fails) || c.Name != "" && fails[next].name != "" {
				return at(c.Line, `this "check" needs an "otherwise fail with" line`)
			}
			j, used[next] = next, true
		}
		c.Message, c.Skip = fails[j].message, fails[j].skip
		switch {
		case c.Each && !c.Skip:
			return at(fails[j].line, `"check each" goes with "otherwise skip it"`)
		case c.Skip && !c.Each:
			return at(fails[j].line, `"skip it" goes with "check each"`)
		}
	}
	if i := slices.Index(used, false); i >= 0 {
		return at(fails[i].line, `this "otherwise" has no "check"`)
	}
	return nil
}

// step reads one statement of a scenario.
func (p *sentence) step(s *Scenario, fails *[]failLine, first bool) error {
	line := p.tokens[0].line
	actions := len(s.Creates) + len(s.Links) + len(s.Deletes) + len(s.Updates) + len(s.Sets)

	if m := namedPattern.FindStringSubmatch(p.peek()); m != nil {
		p.pos++
		word, name := m[1], m[2]
		// The name may be written apart, as in: check (NAME)
		if next := p.peek(); name == "" && len(next) > 2 && next[0] == '(' && next[len(next)-1] == ')' {
			name = next[1 : len(next)-1]
			p.pos++
		}
		if word == "otherwise" {
			return p.otherwise(fails, name, line)
		}
		if actions > 0 || len(*fails) > 0 {
			p.pos = 0
			return p.fail(`"check" goes before the actions`)
		}
		return p.check(s, name, line)
	}
	if len(*fails) > 0 {
		return p.fail(`"otherwise" lines must be last`)
	}

	then := p.accept("then")
	switch {
	case then && first:
		p.pos--
		return p.fail(`the first line has no "then"`)
	case !then && actions > 0:
		return p.fail(`expected "then"`)
	}

	switch {
	case p.accept("create"):
		return p.create(s, line)
	case p.accept("link"):
		return p.linkLine(s, line)
	case p.peek() == "add":
		return p.fail(`write "link" instead of "add"`)
	case p.accept("delete"):
		return p.remove(s, line)
	case p.accept("update"):
		return p.update(s, line)
	case p.peek() == "unlink":
		return p.fail("this action is not supported yet")
	}
	return p.fail(`expected "check", "create", "update", "delete" or "link"`)
}

func (p *sentence) check(s *Scenario, name string, line int) error {
	// "each" may carry the name: check each(CHECK-X)
	each := false
	if word, rest, _ := strings.Cut(p.peek(), "("); word == "each" {
		each = true
		p.pos++
		if rest != "" {
			name = strings.TrimSuffix(rest, ")")
		} else if next := p.peek(); len(next) > 2 && next[0] == '(' && next[len(next)-1] == ')' {
			name = next[1 : len(next)-1]
			p.pos++
		}
	}
	if name != "" && p.pos == len(p.tokens) {
		s.Checks = append(s.Checks, Check{Name: name, Line: line, Use: true, Each: each})
		return nil
	}
	c, err := p.conditions(line)
	if err != nil {
		return err
	}
	c.Name, c.Each = name, each
	s.Checks = append(s.Checks, c)
	return p.end()
}

// conditions reads one check, and any "or" after it.
func (p *sentence) conditions(line int) (Check, error) {
	c, err := p.condition()
	if err != nil {
		return c, err
	}
	c.Line = line
	for p.accept("or") {
		other, err := p.condition()
		if err != nil {
			return c, err
		}
		if c.Field == "" || other.Field == "" {
			return c, p.fail(`"or" only joins "has <field> in" checks so far`)
		}
		other.Line = line
		c.Or = append(c.Or, other)
	}
	return c, nil
}

// condition reads what one check asks.
func (p *sentence) condition() (c Check, err error) {
	switch {
	case p.accept("no"):
		c.Nobody = true
		if c.Current, err = p.entity(); err != nil {
			return c, err
		}
		if err = p.expect("has"); err != nil {
			return c, err
		}
		if c.Field, c.Value, err = p.holding(); err != nil {
			return c, err
		}
	case p.accept("current"):
		if c.Current, err = p.entity(); err != nil {
			return c, err
		}
		if err := p.expect("has"); err != nil {
			return c, err
		}
		c.Absent = p.accept("no")
		if !c.Absent && !p.accept("one") {
			at := p.pos
			if c.Field, c.Value, err = p.holding(); err != nil {
				// A field of the caller's own has no "in".
				if own, ok := p.ownField(at); ok {
					own.Current = c.Current
					return own, nil
				}
				return c, err
			}
		}
	default:
		if strings.HasPrefix(p.peek(), "entity.") {
			if c.Record, err = p.entity(); err != nil {
				return c, err
			}
			if p.accept("has") {
				return p.lacks(c)
			}
		} else {
			c.Link = p.peek()
			if !namePattern.MatchString(c.Link) {
				return c, p.fail(`expected "current", a link name or entity.<name>`)
			}
			p.pos++
		}
		for _, word := range []string{"belongs", "to"} {
			if err := p.expect(word); err != nil {
				return c, err
			}
		}
		if c.Record != "" && !p.accept("current") {
			return p.belongs(c)
		}
		if c.Record == "" {
			if err := p.expect("current"); err != nil {
				return c, err
			}
		}
	}
	if c.Nobody {
		p.accept("current") // "in current entity.team" reads the same
	}
	if c.Target, err = p.entity(); err != nil {
		return c, err
	}
	if c.Record != "" && p.accept("via") {
		rest, ok := strings.CutPrefix(p.peek(), "entity."+c.Record+".")
		if !ok || !namePattern.MatchString(rest) {
			return c, p.fail("expected entity." + c.Record + ".<link>")
		}
		c.Via = rest
		p.pos++
	}
	return c, nil
}

// sent reads "new-<name>", a value the caller sends.
func (p *sentence) sent() (string, bool) {
	name, ok := strings.CutPrefix(p.peek(), "new-")
	if !ok || !namePattern.MatchString(name) {
		return "", false
	}
	p.pos++
	return name, true
}

// free reads: entity.a has no entity.b [or belongs to current entity.b]
func (p *sentence) free(c Check) (Check, error) {
	c.Free = true
	var err error
	if c.Target, err = p.entity(); err != nil {
		return c, err
	}
	if p.accept("or", "belongs", "to", "current") {
		other, err := p.entity()
		if err != nil {
			return c, err
		}
		if other != c.Target {
			return c, p.fail("expected entity." + c.Target)
		}
		c.Same = true
	}
	return c, nil
}

// ownField reads: <field> "value", with nothing after but "or".
func (p *sentence) ownField(at int) (Check, bool) {
	back := p.pos
	p.pos = at
	c := Check{Field: p.peek()}
	if namePattern.MatchString(c.Field) {
		p.pos++
		var ok bool
		if c.Value, ok = p.quoted(); ok && (p.pos == len(p.tokens) || p.peek() == "or") {
			return c, true
		}
	}
	p.pos = back
	return c, false
}

// lacks reads: entity.a has no <field> [[of] <value>] in entity.b
func (p *sentence) lacks(c Check) (Check, error) {
	c.Subject, c.Record, c.Absent = c.Record, "", true
	if err := p.expect("no"); err != nil {
		return c, err
	}
	if strings.HasPrefix(p.peek(), "entity.") {
		return p.free(c)
	}
	c.Field = p.peek()
	if !namePattern.MatchString(c.Field) {
		return c, p.fail("expected a field name")
	}
	p.pos++
	// "of" is optional before the value.
	of := p.accept("of")
	if c.ParamName, c.Param = p.sent(); !c.Param {
		var ok bool
		if c.Value, ok = p.quoted(); !ok && (of || p.peek() != "in") {
			return c, p.fail(`expected a value in "quotes", or new-` + c.Field)
		}
	}
	if err := p.expect("in"); err != nil {
		return c, err
	}
	var err error
	c.Target, err = p.entity()
	return c, err
}

// belongs reads the end of: entity.a belongs to entity.b.<link>
func (p *sentence) belongs(c Check) (Check, error) {
	c.Subject, c.Record = c.Record, ""
	target, link, ok := strings.Cut(strings.TrimPrefix(p.peek(), "entity."), ".")
	if !strings.HasPrefix(p.peek(), "entity.") || !ok || !namePattern.MatchString(target) || !namePattern.MatchString(link) {
		return c, p.fail(`expected "current" or entity.<name>.<link>`)
	}
	c.Target, c.TargetLink = target, link
	p.pos++
	return c, nil
}

// update reads: update entity.a [with <name>, ...]
func (p *sentence) update(s *Scenario, line int) error {
	if p.accept("current") {
		return p.setField(s, line, true)
	}
	// "entity.a.<field> to ..." changes one value of a named record.
	if strings.Count(p.peek(), ".") == 2 {
		return p.setField(s, line, false)
	}
	if !p.accept("one") {
		p.accept("the")
	}
	u := UpdateLine{Line: line}
	var err error
	if u.Entity, err = p.entity(); err != nil {
		return err
	}
	if p.accept("with") {
		for {
			item := p.peek()
			if !namePattern.MatchString(item) {
				return p.fail("expected a field or link name")
			}
			p.pos++
			u.With = append(u.With, item)
			if !p.accept(",") && !p.accept("and") && !p.newLine() {
				break
			}
		}
	}
	s.Updates = append(s.Updates, u)
	return p.end()
}

// setField reads the end of: update entity.a.<field> to "value"
func (p *sentence) setField(s *Scenario, line int, current bool) error {
	name, ok := strings.CutPrefix(p.peek(), "entity.")
	set := SetLine{Line: line, Current: current}
	var dotted bool
	set.Entity, set.Field, dotted = strings.Cut(name, ".")
	if !ok || !dotted || !namePattern.MatchString(set.Entity) || !namePattern.MatchString(set.Field) {
		return p.fail("expected entity.<name>.<field>")
	}
	p.pos++
	if err := p.expect("to"); err != nil {
		return err
	}
	if set.ParamName, set.Param = p.sent(); !set.Param {
		if set.Value, ok = p.quoted(); !ok {
			return p.fail(`expected a value in "quotes", or new-` + set.Field)
		}
	}
	s.Sets = append(s.Sets, set)
	return p.end()
}

func (p *sentence) remove(s *Scenario, line int) error {
	if !p.accept("one") {
		p.accept("the")
	}
	d := DeleteLine{Line: line}
	var err error
	if d.Entity, err = p.entity(); err != nil {
		return err
	}
	s.Deletes = append(s.Deletes, d)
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
			item, skip := strings.CutSuffix(p.peek(), "?")
			if !namePattern.MatchString(strings.TrimPrefix(item, "entity.")) {
				return p.fail("expected a field name or entity.<name>")
			}
			p.pos++
			w := With{Item: item, Skippable: skip}
			if p.accept("=") {
				key, skip := strings.CutSuffix(p.peek(), "?")
				if !keyPattern.MatchString(key) {
					return p.fail("expected the name the caller sends")
				}
				w.Key, w.Skippable = key, w.Skippable || skip
				p.pos++
			}
			c.With = append(c.With, w)
			if !p.accept(",") && !p.accept("and") && !p.newLine() {
				break
			}
		}
	}
	s.Creates = append(s.Creates, c)
	return p.end()
}

func (p *sentence) linkLine(s *Scenario, line int) error {
	l := LinkLine{Line: line}
	side := func() (End, error) {
		end := End{Current: p.accept("current")}
		if !end.Current {
			p.accept("the")
			end.Other = p.accept("other")
		}
		var err error
		if end.Entity, err = p.entity(); err != nil {
			return end, err
		}
		return end, nil
	}
	// A link with nothing else joins two records the caller names.
	alone := len(s.Creates)+len(s.Updates)+len(s.Deletes) == 0
	// known refuses an end that nothing has named yet.
	known := func(end End, at int) error {
		created := slices.ContainsFunc(s.Creates, func(c CreateLine) bool { return c.Entity == end.Entity })
		updated := slices.ContainsFunc(s.Updates, func(u UpdateLine) bool { return u.Entity == end.Entity })
		if end.Current || end.Other || created || updated || alone && !l.Left.Current {
			return nil
		}
		p.pos = at
		return p.fail("this is used before it is introduced")
	}

	var err error
	if l.Left, err = side(); err != nil {
		return err
	}
	leftAt := p.pos - 1
	if err := p.expect("to"); err != nil {
		return err
	}
	if l.Right, err = side(); err != nil {
		return err
	}
	if err := known(l.Left, leftAt); err != nil {
		return err
	}
	if err := known(l.Right, p.pos-1); err != nil {
		return err
	}
	if p.accept("via") {
		rest, ok := strings.CutPrefix(p.peek(), "entity.")
		l.ViaEntity, l.Via, _ = strings.Cut(rest, ".")
		if !ok || !namePattern.MatchString(l.ViaEntity) || !namePattern.MatchString(l.Via) {
			return p.fail("expected entity.<name>.<link>")
		}
		p.pos++
	}
	if p.accept("with") {
		for {
			set := Set{Field: p.peek()}
			if !namePattern.MatchString(set.Field) {
				return p.fail("expected a field name")
			}
			p.pos++
			var ok bool
			if set.Skippable = p.accept("new-" + set.Field + "?"); set.Skippable {
				set.Param = true
			} else if set.Param = p.accept("new-" + set.Field); !set.Param {
				if set.Value, ok = p.quoted(); !ok {
					return p.fail(`expected a value in "quotes"`)
				}
			}
			l.With = append(l.With, set)
			if !p.accept(",") && !p.accept("and") {
				break
			}
		}
	}
	s.Links = append(s.Links, l)
	return p.end()
}

func (p *sentence) otherwise(fails *[]failLine, name string, line int) error {
	if p.accept("skip", "it") {
		*fails = append(*fails, failLine{name: name, line: line, skip: true})
		return p.end()
	}
	for _, word := range []string{"fail", "with"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	message, ok := p.quoted()
	if !ok {
		return p.fail(`expected a message in "quotes"`)
	}
	*fails = append(*fails, failLine{name: name, message: message, line: line})
	return p.end()
}
