package parser

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const suffix = ".entity.vf"

var (
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	types       = []string{"text", "number", "decimal", "date", "datetime", "yes-no", "email", "enums", "time-dd:hh:mm", "secret"}
	reserved    = []string{"one", "the", "has", "have", "may", "many", "unique",
		"as", "with", "at", "and", "no", "its", "id", "authenticates"}
)

// Parse reads one entity file. It reports every bad sentence, not just the first.
func Parse(path, src string) (*File, error) {
	name, ok := strings.CutSuffix(filepath.Base(path), suffix)
	if !ok || !namePattern.MatchString(name) {
		return nil, fmt.Errorf("%s: file name must look like user%s", path, suffix)
	}

	file := &File{Path: path, Entity: name}
	var errs []error
	pending := &pendingRule{}
	for _, s := range sentences(src) {
		p := &sentence{path: path, tokens: s, file: file, rule: pending}
		if err := p.parse(); err != nil {
			errs = append(errs, err)
			*pending = pendingRule{}
		}
	}
	if pending.name != "" || pending.check != nil {
		errs = append(errs, fmt.Errorf("%s:%d: a rule needs a \"check\" line and an \"otherwise\" line", path, pending.line))
	}
	return file, errors.Join(errs...)
}

// sentence walks the tokens of one sentence.
type sentence struct {
	path   string
	tokens []token
	pos    int
	file   *File
	rule   *pendingRule
}

// pendingRule holds a rule until its "otherwise" line arrives.
type pendingRule struct {
	name  string
	check *Rule
	line  int
}

var ruleName = regexp.MustCompile(`^\(([^()]+)\)$`)

func (p *sentence) parse() error {
	if m := ruleName.FindStringSubmatch(p.peek()); m != nil {
		if p.rule.name != "" || p.rule.check != nil {
			return p.fail("finish the rule above first")
		}
		p.rule.name, p.rule.line = m[1], p.tokens[p.pos].line
		p.pos++
		if p.pos == len(p.tokens) {
			return nil
		}
		return p.fail("a rule name goes on its own line")
	}
	if p.peek() == "check" {
		if p.pos+1 < len(p.tokens) && (p.tokens[p.pos+1].text == "current" || p.tokens[p.pos+1].text == "no") {
			return p.sharedCheck()
		}
		if strings.HasPrefix(p.rule.name, sharedPrefix) {
			return p.fail(`"CHECK-" names a shared check, which asks about "current entity.<name>"`)
		}
		return p.ruleCheck()
	}
	if p.peek() == "otherwise" {
		return p.ruleOtherwise()
	}
	if p.rule.name != "" || p.rule.check != nil {
		return p.fail(`expected the rest of the rule: "check", then "otherwise"`)
	}
	if p.peek() == "log" {
		return p.log()
	}
	if p.accept("--plural") {
		return p.plural()
	}
	if p.peek() == "deleting" {
		return p.fail(`write "on delete remove", "clear" or "block" after the link instead`)
	}
	if err := p.expect("one"); err != nil {
		return err
	}
	if err := p.subject(); err != nil {
		return err
	}

	line := p.tokens[0].line
	if p.accept("authenticates") {
		return p.signIn(line)
	}
	optional := p.accept("may", "have")
	if !optional && !p.accept("has") {
		return p.fail(`expected "has" or "may have"`)
	}

	if p.accept("many") {
		target, err := p.entity()
		if err != nil {
			return err
		}
		r := Relation{Target: target, Many: true, Optional: optional, Line: line}
		for p.accept("with") || p.accept(",", "with") {
			f, err := p.field(false)
			if err != nil {
				return err
			}
			r.With = append(r.With, f)
		}
		p.file.Relations = append(p.file.Relations, r)
		return p.end()
	}
	return p.items(optional)
}

const sharedPrefix = "CHECK-"

// sharedCheck reads a check that scenarios use by name:
//
//	(CHECK-BOARD-MEMBER)
//	check current entity.user has role in entity.board
func (p *sentence) sharedCheck() error {
	if p.rule.check != nil {
		return p.fail(`the rule above still needs its "otherwise" line`)
	}
	if !strings.HasPrefix(p.rule.name, sharedPrefix) {
		return p.fail(`a check about the caller needs a name above it, such as "(CHECK-BOARD-MEMBER)"`)
	}
	line := p.tokens[p.pos].line
	p.pos++
	c, err := p.conditions(line)
	if err != nil {
		return err
	}
	if p.peek() == "otherwise" {
		return p.fail(`each scenario writes its own "otherwise" for a shared check`)
	}
	c.Name = p.rule.name
	p.file.Checks = append(p.file.Checks, c)
	*p.rule = pendingRule{}
	return p.end()
}

// check reads: check <link> belongs to the entity.<other>
// An indented "otherwise" may follow in the same sentence.
func (p *sentence) ruleCheck() error {
	if p.rule.check != nil {
		return p.fail(`the rule above still needs its "otherwise" line`)
	}
	r := &Rule{Name: p.rule.name, Line: p.tokens[p.pos].line}
	p.pos++
	if strings.HasPrefix(p.peek(), "entity.") {
		return p.keepRule(r)
	}
	if p.accept("linked") {
		return p.sameRule(r)
	}
	r.Link = p.peek()
	if !namePattern.MatchString(r.Link) || slices.Contains(reserved, r.Link) {
		return p.fail("expected a link name")
	}
	p.pos++
	var err error
	if value, ok := p.quoted(); ok {
		r.Value = value
		if err := p.expect("never"); err != nil {
			return err
		}
	}
	if r.Value != "" || p.accept("never") {
		if err := p.expect("loops"); err != nil {
			return err
		}
		r.Loops = true
		return p.ruleBody(r)
	}
	if p.accept("has") {
		if r.Field, r.Value, err = p.holding(); err != nil {
			return err
		}
		if err := p.expect("the"); err != nil {
			return err
		}
	} else {
		for _, word := range []string{"belongs", "to", "the"} {
			if err := p.expect(word); err != nil {
				return err
			}
		}
	}
	if r.Other, err = p.entity(); err != nil {
		return err
	}
	return p.ruleBody(r)
}

// ruleBody holds a finished "check" until its "otherwise" arrives.
func (p *sentence) ruleBody(r *Rule) error {
	p.rule.check, p.rule.line = r, r.Line
	if p.peek() == "otherwise" {
		return p.ruleOtherwise()
	}
	return p.end()
}

// sameRule reads: linked entity.a has the same entity.b
func (p *sentence) sameRule(r *Rule) (err error) {
	r.Linked = true
	if r.Member, err = p.entity(); err != nil {
		return err
	}
	for _, word := range []string{"has", "the", "same"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	if r.Other, err = p.entity(); err != nil {
		return err
	}
	return p.ruleBody(r)
}

// keepRule reads: entity.a keeps at least one entity.b with <field> "value"
func (p *sentence) keepRule(r *Rule) (err error) {
	if r.Group, err = p.entity(); err != nil {
		return err
	}
	for _, word := range []string{"keeps", "at", "least", "one"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	if r.Member, err = p.entity(); err != nil {
		return err
	}
	if err := p.expect("with"); err != nil {
		return err
	}
	r.Field = p.peek()
	if !namePattern.MatchString(r.Field) {
		return p.fail("expected a field name")
	}
	p.pos++
	var ok bool
	if r.Value, ok = p.quoted(); !ok {
		return p.fail(`expected a value in "quotes"`)
	}
	p.rule.check, p.rule.line = r, r.Line
	if p.peek() == "otherwise" {
		return p.ruleOtherwise()
	}
	return p.end()
}

// holding reads the rest of: has <field> ["value"] in
func (p *sentence) holding() (field, value string, err error) {
	field = p.peek()
	if !namePattern.MatchString(field) || slices.Contains(reserved, field) {
		return "", "", p.fail("expected a field name")
	}
	p.pos++
	if text, ok := p.quoted(); ok {
		value = text
	}
	return field, value, p.expect("in")
}

// otherwise reads: otherwise fail with "<message>"
func (p *sentence) ruleOtherwise() error {
	r := p.rule.check
	if r == nil {
		return p.fail(`"otherwise" needs a "check" line above it`)
	}
	p.pos++
	for _, word := range []string{"fail", "with"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	message, ok := p.quoted()
	if !ok {
		return p.fail(`expected a message in "quotes"`)
	}
	r.Message = message
	if r.Name == "" {
		r.Name = fmt.Sprintf("RULE-%03d", len(p.file.Rules)+1)
	}
	p.file.Rules = append(p.file.Rules, *r)
	*p.rule = pendingRule{}
	return p.end()
}

// plural reads: --plural=<word>
func (p *sentence) plural() error {
	f := p.file
	if f.Plural != "" || f.SignIn != nil || len(f.Fields)+len(f.Relations) > 0 {
		p.pos--
		return p.fail("--plural goes once, at the top of the file")
	}
	if err := p.expect("="); err != nil {
		return err
	}
	if !namePattern.MatchString(p.peek()) {
		return p.fail("expected a plural name")
	}
	f.Plural = p.peek()
	p.pos++
	return p.end()
}

// signIn reads: authenticates with <field> and password
func (p *sentence) signIn(line int) error {
	if err := p.expect("with"); err != nil {
		return err
	}
	name := p.peek()
	if !namePattern.MatchString(name) || slices.Contains(reserved, name) {
		return p.fail("expected a field name")
	}
	p.pos++
	for _, word := range []string{"and", "password"} {
		if err := p.expect(word); err != nil {
			return err
		}
	}
	if p.file.SignIn != nil {
		return p.fail("sign-in is already stated")
	}
	p.file.SignIn = &SignIn{Field: name, Line: line}
	return p.end()
}

// log reads one of: log entity.<name> creation, deletion,
// or updates in <field>, <field>
func (p *sentence) log() error {
	line := p.tokens[p.pos].line
	p.pos++
	if err := p.subject(); err != nil {
		return err
	}
	if p.file.Log == nil {
		p.file.Log = &Log{Line: line}
	}
	l := p.file.Log
	twice := func(what string) error {
		return fmt.Errorf("%s:%d: %s is already logged", p.path, line, what)
	}
	switch {
	case p.accept("creation"):
		if l.Creation {
			return twice("creation")
		}
		l.Creation, l.CreationLine = true, line
	case p.accept("deletion"):
		if l.Deletion {
			return twice("deletion")
		}
		l.Deletion, l.DeletionLine = true, line
	case p.accept("updates", "in"):
		if len(l.Updates) > 0 {
			return twice("updates")
		}
		var names []string
		for {
			name := p.peek()
			if !namePattern.MatchString(name) || slices.Contains(reserved, name) {
				return p.fail("expected a field or link name")
			}
			if slices.Contains(names, name) {
				return p.fail("this name is listed twice")
			}
			names = append(names, name)
			p.pos++
			if !p.accept(",") && !p.newLine() {
				break
			}
		}
		if err := p.end(); err != nil {
			return err
		}
		l.Updates, l.UpdatesLine = names, line
		return nil
	default:
		return p.fail(`expected "creation", "updates in" or "deletion"`)
	}
	return p.end()
}

// subject checks that the sentence is about this file's entity.
func (p *sentence) subject() error {
	name, err := p.entity()
	if err != nil {
		return err
	}
	if name != p.file.Entity {
		p.pos--
		return p.fail("this file can only define entity." + p.file.Entity)
	}
	return nil
}

// items reads a list of fields and single links.
// Commas or new lines separate them.
// Nothing is kept unless the whole sentence is valid.
func (p *sentence) items(optional bool) error {
	var fields []Field
	var links []Relation
	for {
		if p.peek() == "one" {
			link, err := p.link(optional)
			if err != nil {
				return err
			}
			links = append(links, link)
		} else {
			f, err := p.field(optional)
			if err != nil {
				return err
			}
			fields = append(fields, f)
		}
		if !p.accept(",") && !p.newLine() {
			break
		}
	}
	if err := p.end(); err != nil {
		return err
	}
	p.file.Fields = append(p.file.Fields, fields...)
	p.file.Relations = append(p.file.Relations, links...)
	return nil
}

// link reads: one entity.<other> [with fieldname <name>] [on delete <action>]
func (p *sentence) link(optional bool) (Relation, error) {
	r := Relation{Optional: optional, Line: p.tokens[p.pos].line}
	p.pos++
	var err error
	if r.Target, err = p.entity(); err != nil {
		return r, err
	}
	if p.accept("with", "fieldname") {
		name := p.peek()
		if !namePattern.MatchString(name) || slices.Contains(reserved, name) {
			return r, p.fail("expected a link name")
		}
		r.Name = name
		p.pos++
	}
	if p.accept("on", "delete") {
		if !slices.Contains([]string{"block", "remove", "clear"}, p.peek()) {
			return r, p.fail(`expected "block", "remove" or "clear"`)
		}
		r.OnDelete = p.peek()
		p.pos++
	}
	return r, nil
}

// newLine reports whether the next word starts a new line.
func (p *sentence) newLine() bool {
	return p.pos > 0 && p.pos < len(p.tokens) && p.tokens[p.pos].line > p.tokens[p.pos-1].line
}

// The units of "<n> days from now".
var units = map[string]time.Duration{
	"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour, "week": 7 * 24 * time.Hour,
}

// fromNow reads: <n> minutes|hours|days|weeks from now
func (p *sentence) fromNow(f *Field, n int) error {
	if f.Type != "datetime" {
		return p.fail(`"from now" only works on datetime fields`)
	}
	if n < 1 || n > 10000 {
		return p.fail("expected a number from 1 to 10000")
	}
	p.pos++
	unit, ok := units[strings.TrimSuffix(p.peek(), "s")]
	if !ok {
		return p.fail(`expected "minutes", "hours", "days" or "weeks"`)
	}
	p.pos++
	if !p.accept("from", "now") {
		return p.fail(`expected "from now"`)
	}
	f.Default, f.Ahead = new("now"), time.Duration(n)*unit
	return nil
}

// field reads: [unique] <name> [as <type>] [with <limit> [and <limit>]]
func (p *sentence) field(optional bool) (Field, error) {
	f := Field{Type: "text", Optional: optional, Unique: p.accept("unique")}

	name := p.peek()
	if !namePattern.MatchString(name) || slices.Contains(reserved, name) {
		return f, p.fail("expected a field name")
	}
	f.Name, f.Line = name, p.tokens[p.pos].line
	p.pos++

	if p.accept("as") {
		if !slices.Contains(types, p.peek()) {
			return f, p.fail("expected a type: " + strings.Join(types, ", "))
		}
		f.Type = p.peek()
		p.pos++
		if f.Type == "time-dd:hh:mm" {
			f.Type = "time"
		}
		if f.Type == "enums" {
			if err := p.values(&f); err != nil {
				return f, err
			}
		}
	}

	// The app makes a secret itself, so there is nothing else to say about it.
	if f.Type == "secret" {
		if optional {
			return f, p.fail(`a secret must be stated with "has"`)
		}
		if p.peek() == "with" {
			return f, p.fail("a secret takes no default or limits")
		}
		return f, nil
	}

	if p.accept("with", "default") {
		if n, err := strconv.Atoi(p.peek()); err == nil {
			return f, p.fromNow(&f, n)
		}
		if p.peek() == "now" {
			if f.Type != "datetime" {
				return f, p.fail(`"now" only works on datetime fields`)
			}
			value := p.peek()
			p.pos++
			f.Default = &value
			return f, nil
		}
		value, ok := p.quoted()
		if !ok {
			return f, p.fail(`expected a value in "quotes"`)
		}
		if f.Type != "enums" {
			p.pos--
			return f, p.fail("quoted defaults only work on enums so far")
		}
		f.Default = &value
		return f, nil
	}

	if p.accept("with") {
		if f.Type != "text" && f.Type != "email" {
			p.pos--
			return f, p.fail("limits only work on text and email fields so far")
		}
		for {
			if err := p.limit(&f); err != nil {
				return f, err
			}
			// Two limits can share one "characters" at the end.
			counted := p.accept("characters")
			if p.accept("and") {
				continue
			}
			if !counted {
				return f, p.fail(`expected "characters"`)
			}
			break
		}
	}
	return f, nil
}

// values reads the quoted choices of an enum.
func (p *sentence) values(f *Field) error {
	for {
		value, ok := p.quoted()
		if !ok {
			return p.fail(`expected a value in "quotes"`)
		}
		if slices.Contains(f.Values, value) {
			p.pos--
			return p.fail("this value is listed twice")
		}
		f.Values = append(f.Values, value)
		if p.accept("(both", "ways)") {
			f.BothWays = append(f.BothWays, value)
		}
		// A comma before anything else ends the field.
		more := p.pos+1 < len(p.tokens) && p.tokens[p.pos].text == "," &&
			strings.HasPrefix(p.tokens[p.pos+1].text, `"`)
		if !more {
			return nil
		}
		p.pos++
	}
}

// quoted reads one "quoted" word.
func (p *sentence) quoted() (string, bool) {
	text := p.peek()
	if len(text) < 3 || text[0] != '"' || text[len(text)-1] != '"' {
		return "", false
	}
	p.pos++
	return text[1 : len(text)-1], true
}

// limit reads: at most|least <number>
func (p *sentence) limit(f *Field) error {
	var target **int
	switch {
	case p.accept("at", "most"):
		target = &f.AtMost
	case p.accept("at", "least"):
		target = &f.AtLeast
	default:
		return p.fail(`expected "at most" or "at least"`)
	}
	if *target != nil {
		return p.fail("this limit is already set")
	}

	n, err := strconv.Atoi(p.peek())
	if err != nil || n < 1 {
		return p.fail("expected a number above zero")
	}
	p.pos++
	*target = &n

	if f.AtLeast != nil && f.AtMost != nil && *f.AtLeast > *f.AtMost {
		return p.fail(`"at least" is larger than "at most"`)
	}
	return nil
}

// entity reads entity.<name> and returns the name.
func (p *sentence) entity() (string, error) {
	name, ok := strings.CutPrefix(p.peek(), "entity.")
	if !ok || !namePattern.MatchString(name) {
		return "", p.fail("expected entity.<name>")
	}
	p.pos++
	return name, nil
}

func (p *sentence) peek() string {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos].text
	}
	return ""
}

// accept moves past the words only if all of them come next.
func (p *sentence) accept(words ...string) bool {
	if p.pos+len(words) > len(p.tokens) {
		return false
	}
	for i, w := range words {
		if p.tokens[p.pos+i].text != w {
			return false
		}
	}
	p.pos += len(words)
	return true
}

func (p *sentence) expect(word string) error {
	if !p.accept(word) {
		return p.fail(fmt.Sprintf("expected %q", word))
	}
	return nil
}

func (p *sentence) end() error {
	if p.pos < len(p.tokens) {
		return p.fail("unexpected words at the end")
	}
	return nil
}

// fail points at the current token, or just past the last one.
func (p *sentence) fail(message string) error {
	if p.pos < len(p.tokens) {
		t := p.tokens[p.pos]
		return fmt.Errorf("%s:%d:%d: %s, found %q", p.path, t.line, t.col, message, t.text)
	}
	t := p.tokens[len(p.tokens)-1]
	return fmt.Errorf("%s:%d:%d: %s", p.path, t.line, t.col+len([]rune(t.text)), message)
}
