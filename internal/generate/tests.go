package generate

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"vof/internal/model"
	"vof/internal/parser"
)

// quoted matches a Go string.
var quoted = regexp.MustCompile(`"(\\.|[^"\\])*"`)

// obj is one record a test sets up.
type obj struct {
	name   string // the Go variable
	entity *model.Entity
	links  map[string]*obj   // a nil entry means "left empty"
	fields map[string]string // column to Go expression
}

// scene is the records behind one test.
type scene struct {
	w    *writer
	all  []*obj
	me   *obj
	used map[*obj]bool
	// pairs are rows of many-to-many tables.
	pairs []*paired
	// choose picks which side of an "or" the setup satisfies.
	choose map[*model.Check]int
	body   []string // the test's lines after setup
}

// writer derives the tests from the model.
type writer struct {
	m      *model.Model
	byName map[string]*model.Entity
	need   *ledger
	cases  []string // finished functions of the current file
	names  map[string]bool
	err    error
}

func (w *writer) scene() *scene {
	s := &scene{w: w, used: map[*obj]bool{}, choose: map[*model.Check]int{}}
	if w.m.SignIn != nil {
		s.me = &obj{name: "me", entity: w.m.SignIn, links: map[string]*obj{}, fields: map[string]string{}}
		s.all = append(s.all, s.me)
	}
	return s
}

// new adds another record of an entity.
func (s *scene) new(entity string) *obj {
	n := 1
	for _, o := range s.all {
		if o.entity.Name == entity && o != s.me {
			n++
		}
	}
	name := lower(entity)
	if n > 1 || s.me != nil && entity == s.me.entity.Name {
		name = fmt.Sprintf("%s%d", name, n+1)
	}
	o := &obj{name: name, entity: s.w.byName[entity], links: map[string]*obj{}, fields: map[string]string{}}
	s.all = append(s.all, o)
	return o
}

// set points a link at a record. It fails if the link is already decided otherwise.
func set(o *obj, link string, to *obj) bool {
	if old, ok := o.links[link]; ok {
		return old == to
	}
	o.links[link] = to
	return true
}

// keep fills links so the entity's rules hold.
func (s *scene) keep(o *obj) bool {
	for _, g := range s.w.m.Guards {
		if g.Same == nil || g.Entity != o.entity {
			continue
		}
		for _, r := range model.SelfLinks(o.entity) {
			theirs := o.links[r.Name]
			if theirs == nil {
				continue
			}
			shared := o.links[g.Same.Name]
			if shared == nil {
				if shared = theirs.links[g.Same.Name]; shared == nil {
					shared = s.new(g.Same.Target)
				}
				o.links[g.Same.Name] = shared
			}
			if !set(theirs, g.Same.Name, shared) {
				return false
			}
		}
	}
	for _, r := range o.entity.Rules {
		theirs := o.links[r.Link.Name]
		if theirs == nil {
			continue
		}
		if r.Member != nil {
			group := o.links[r.Shared.Name]
			if group == nil {
				if _, decided := o.links[r.Shared.Name]; decided {
					return false
				}
				group = s.new(r.Shared.Target)
				o.links[r.Shared.Name] = group
			}
			s.pair(r.Member, group, theirs)
			continue
		}
		shared := o.links[r.Shared.Name]
		if shared == nil {
			if _, decided := o.links[r.Shared.Name]; decided {
				return false
			}
			if shared = theirs.links[r.Theirs.Name]; shared == nil {
				shared = s.new(r.Shared.Target)
			}
			o.links[r.Shared.Name] = shared
		}
		if !set(theirs, r.Theirs.Name, shared) {
			return false
		}
	}
	return true
}

// ref is the Go expression for a record's ID.
func (s *scene) ref(o *obj) string {
	s.used[o] = true
	if o == s.me {
		return "me.id"
	}
	return o.name
}

func (s *scene) add(format string, args ...any) {
	s.body = append(s.body, fmt.Sprintf(format, args...))
}

// setup writes the lines that create the records, each after what it needs.
func (s *scene) setup(signIn bool) []string {
	var lines []string
	done := map[*obj]bool{}
	var emit func(o *obj)
	joined := map[*paired]bool{}
	join := func(p *paired) {
		if joined[p] {
			return
		}
		joined[p] = true
		row := s.pairRow(p)
		emit(p.a)
		emit(p.b)
		lines = append(lines, "a.join("+row+")")
	}
	emit = func(o *obj) {
		if done[o] {
			return
		}
		done[o] = true
		values := map[string]string{}
		maps.Copy(values, o.fields)
		for _, link := range slices.Sorted(maps.Keys(o.links)) {
			if to := o.links[link]; to != nil {
				values[snake(link)+"_id"] = s.ref(to) // marks it used first
				emit(to)
			}
		}
		// A rule's pair must be there before the record that relies on it.
		for _, r := range o.entity.Rules {
			group, member := o.links[r.Shared.Name], o.links[r.Link.Name]
			if r.Member == nil || group == nil || member == nil {
				continue
			}
			for _, p := range []*paired{s.paired(group, member), s.paired(member, group)} {
				if p != nil {
					join(p)
				}
			}
		}
		made := fmt.Sprintf("a.new%s(%s)", exported(o.entity.Name), literal(values))
		switch {
		case o == s.me && signIn:
			lines = append(lines, "me := a.signedIn("+made+")")
		case o == s.me:
			switch {
			case s.used[o]:
				lines = append(lines, "me := struct{ id int64 }{"+made+"}")
			case len(values) > 0:
				lines = append(lines, made)
			}
		default:
			lines = append(lines, o.name+"\x00"+made)
		}
	}
	// A pair names its records, so they need variables.
	for _, p := range s.pairs {
		s.pairRow(p)
	}
	// Records nothing points at still need making.
	for _, o := range s.all {
		if o != s.me {
			emit(o)
		}
	}
	if s.me != nil {
		emit(s.me)
	}
	for _, p := range s.pairs {
		join(p)
	}
	for i, line := range lines {
		name, made, ok := strings.Cut(line, "\x00")
		if !ok {
			continue
		}
		lines[i] = made
		word := regexp.MustCompile(`(^|[^\w"-])` + name + `($|[^\w"=-])`)
		// A message may hold the name as a plain word, which is not a use.
		used := func(line string) bool { return word.MatchString(quoted.ReplaceAllString(line, `""`)) }
		if slices.ContainsFunc(append(slices.Clone(lines[i+1:]), s.body...), used) {
			lines[i] = name + " := " + made
		}
	}
	return lines
}

// literal writes a Go row, with keys in order.
func literal(values map[string]string) string {
	if len(values) == 0 {
		return "nil"
	}
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		parts = append(parts, strconv.Quote(key)+": "+values[key])
	}
	return "row{" + strings.Join(parts, ", ") + "}"
}

// test finishes one function, and records what it proves.
// A name used twice gets a number.
func (w *writer) test(s *scene, name, comment string, signIn bool, proves ...string) {
	base := name
	for i := 2; w.names[name]; i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	w.names[name] = true
	lines := append([]string{"a := start(t)"}, s.setup(signIn)...)
	lines = append(lines, s.body...)
	w.cases = append(w.cases, fmt.Sprintf("// %s\nfunc Test%s(t *testing.T) {\n\t%s\n}\n",
		comment, name, strings.Join(lines, "\n\t")))
	w.prove(name, proves...)
}

func (w *writer) prove(test string, proves ...string) {
	for _, key := range proves {
		// A test claiming something unlisted is a bug in voc.
		if !w.need.known[key] && w.err == nil {
			w.err = fmt.Errorf("Test%s claims %q, which nothing asks for", test, key)
		}
		if w.need.proven[key] == "" {
			w.need.proven[key] = "Test" + test
		}
	}
}

// cannot says why no test could prove something.
func (w *writer) cannot(key, format string, args ...any) {
	if w.need.why[key] == "" {
		w.need.why[key] = fmt.Sprintf(format, args...)
	}
}

const notTested = "// Not tested: "

// Untested lists the promises no generated test proves.
func Untested(files map[string][]byte) []string {
	var out []string
	for line := range strings.Lines(string(files[coveragePath])) {
		if reason, ok := strings.CutPrefix(line, notTested); ok {
			out = append(out, strings.TrimSpace(reason))
		}
	}
	return out
}

const coveragePath = "tests/vof_coverage_gen_test.go"

// report writes what every .vf promise is proved by.
func (l *ledger) report() []byte {
	var tested, missing strings.Builder
	for _, o := range l.all {
		if test := l.proven[o.id]; test != "" {
			fmt.Fprintf(&tested, "// %s: %s\n//     %s\n", o.at, o.text, test)
			continue
		}
		reason := cmp.Or(l.why[o.id], "voc writes no test for this yet")
		fmt.Fprintf(&missing, "%s%s: %s (%s)\n", notTested, o.at, o.text, reason)
	}
	return []byte(Header + "\n// Every promise in the .vf files, and the test that proves it.\n//\n" +
		missing.String() + "//\n" + tested.String() + "\npackage tests\n")
}

// fields and links of an entity, by name.
func field(e *model.Entity, name string) *parser.Field {
	i := slices.IndexFunc(e.Fields, func(f parser.Field) bool { return f.Name == name })
	if i < 0 {
		return nil
	}
	return &e.Fields[i]
}

func reference(e *model.Entity, name string) *model.Reference {
	i := slices.IndexFunc(e.References, func(r model.Reference) bool { return r.Name == name })
	if i < 0 {
		return nil
	}
	return &e.References[i]
}

func limit(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// factory writes the helper that inserts one record with every required value.
func (w *writer) factory(e *model.Entity) string {
	var out strings.Builder
	name := exported(e.Name)
	fmt.Fprintf(&out, "// new%s puts %s %s in the database.\n", name, article(e.Name), words(e.Name))
	fmt.Fprintf(&out, "func (a *app) new%s(set row) int64 {\n\ta.t.Helper()\n", name)
	out.WriteString("\tvalues := row{}\n\tmaps.Copy(values, set)\n")
	missing := func(column, value string) {
		fmt.Fprintf(&out, "\tif _, ok := values[%q]; !ok {\n\t\tvalues[%q] = %s\n\t}\n", column, column, value)
	}
	for _, f := range e.Fields {
		if f.Optional {
			continue
		}
		var value string
		switch f.Type {
		case "email":
			value = `fmt.Sprintf("u%d@example.com", a.next())`
		case "number":
			value = "a.next()"
		case "decimal":
			value = `fmt.Sprintf("%d.5", a.next())`
		case "yes-no":
			value = "false"
			if f.Unique {
				value = "a.next()%2 == 0"
			}
		case "date", "datetime":
			value = "someTime()"
			if f.Unique {
				value = "someTime().AddDate(0, 0, a.next())"
			}
		case "time":
			value = "anHour"
			if f.Unique {
				value = "time.Duration(a.next()) * anHour"
			}
		case "enums":
			first := f.Values[0]
			if f.Default != nil {
				first = *f.Default
			}
			value = strconv.Quote(first)
			if f.Unique {
				value = fmt.Sprintf("%#v[a.next()%%%d]", f.Values, len(f.Values))
			}
		default:
			value = fmt.Sprintf(`fit(fmt.Sprintf("%s %%d", a.next()), %d, %d)`, f.Name, limit(f.AtLeast), limit(f.AtMost))
		}
		missing(ident(f.Name), value)
	}
	if e.SignIn != "" {
		missing("password_hash", "passwordHash()")
	}
	// Links that rules share come first, so the linked record can match.
	refs := slices.Clone(e.References)
	shared := func(r model.Reference) bool {
		return slices.ContainsFunc(e.Rules, func(x model.Rule) bool { return x.Shared.Name == r.Name })
	}
	slices.SortStableFunc(refs, func(a, b model.Reference) int {
		switch {
		case shared(a) == shared(b):
			return 0
		case shared(a):
			return -1
		}
		return 1
	})
	for _, r := range refs {
		if r.Optional {
			continue
		}
		with := "nil"
		for _, rule := range e.Rules {
			if rule.Link.Name == r.Name && rule.Member == nil {
				with = fmt.Sprintf("row{%q: values[%q]}", snake(rule.Theirs.Name)+"_id", snake(rule.Shared.Name)+"_id")
			}
		}
		missing(snake(r.Name)+"_id", fmt.Sprintf("a.new%s(%s)", exported(r.Target), with))
	}
	// A required link with a membership rule needs its pair first.
	for _, rule := range e.Rules {
		if rule.Member == nil || rule.Link.Optional {
			continue
		}
		table, a, b := pairTable(w.m, rule.Member.Pair)
		columns := map[string]string{rule.Member.Group: snake(rule.Shared.Name), rule.Member.Other(): snake(rule.Link.Name)}
		row := pairValues(rule.Member.Pair)
		if rule.Member.Value != "" {
			row[ident(rule.Member.Field)] = strconv.Quote(rule.Member.Value)
		}
		row[snake(a.Name)+"_id"] = fmt.Sprintf("values[%q]", columns[a.Name]+"_id")
		row[snake(b.Name)+"_id"] = fmt.Sprintf("values[%q]", columns[b.Name]+"_id")
		fmt.Fprintf(&out, "\ta.join(%q, %s)\n", table, literal(row))
	}
	fmt.Fprintf(&out, "\treturn a.insert(%q, values)\n}\n", ident(e.Plural))
	return out.String()
}

// required reports a loop of required links, which no record can satisfy first.
func (w *writer) required(e *model.Entity, seen []string) bool {
	if slices.Contains(seen, e.Name) {
		return true
	}
	return slices.ContainsFunc(e.References, func(r model.Reference) bool {
		return !r.Optional && w.required(w.byName[r.Target], append(seen, e.Name))
	})
}

// tests adds a test file for every scenario, the helpers they share,
// and a report of what they prove.
func tests(m *model.Model, module string, files map[string][]byte) error {
	w := &writer{m: m, byName: map[string]*model.Entity{}, names: map[string]bool{}, need: obligations(m)}
	for _, e := range m.Entities {
		w.byName[e.Name] = e
	}
	for _, e := range m.Entities {
		if w.required(e, nil) {
			for _, o := range w.need.all {
				w.cannot(o.id, "required links form a loop, so nothing can be set up")
			}
			files[coveragePath] = w.need.report()
			return nil
		}
	}

	done := func(scenario string) error {
		if len(w.cases) == 0 {
			return nil
		}
		code := strings.Join(w.cases, "\n")
		var out bytes.Buffer
		out.WriteString(Header + "\n// From the " + scenario + " scenario.\n\npackage tests\n\nimport (\n")
		for _, pkg := range []string{"fmt", "slices", "strings", "testing"} {
			if pkg == "testing" || strings.Contains(code, pkg+".") {
				out.WriteString(strconv.Quote(pkg) + "\n")
			}
		}
		out.WriteString(")\n\n" + code)
		path := "tests/" + snake(scenario) + "_gen_test.go"
		src, err := format.Source(out.Bytes())
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		files[path] = src
		w.cases = nil
		return w.err
	}

	for _, c := range m.Creates {
		w.create(c)
		if err := done(c.Name); err != nil {
			return err
		}
	}
	for _, u := range m.Updates {
		w.update(u)
		if err := done(u.Name); err != nil {
			return err
		}
	}
	for _, d := range m.Deletes {
		w.remove(d)
		if err := done(d.Name); err != nil {
			return err
		}
	}
	for _, l := range m.Lists {
		w.list(l)
		if err := done(l.Name); err != nil {
			return err
		}
	}
	for _, one := range m.Singles {
		w.single(one)
		if err := done(one.Name); err != nil {
			return err
		}
	}
	for _, one := range m.Rosters {
		w.roster(one)
		if err := done(one.Name); err != nil {
			return err
		}
	}
	for _, e := range m.Enrolments {
		w.enrolment(e)
		if err := done(e.Name); err != nil {
			return err
		}
	}
	for _, e := range m.Entities {
		w.links(e)
		if err := done(e.Name + "-links"); err != nil {
			return err
		}
	}
	for _, k := range m.Keeps {
		w.keeps(k)
		if err := done(keepName(k)); err != nil {
			return err
		}
	}
	for _, p := range m.Pairings {
		w.pairing(p)
		if err := done(p.Name); err != nil {
			return err
		}
	}
	for _, r := range m.Reactions {
		w.reaction(r)
		if err := done(r.Name); err != nil {
			return err
		}
	}
	w.session()
	if err := done("sign-in"); err != nil {
		return err
	}

	data := struct {
		Module, SignIn, Field, Table, Key string
		Factories                         []string
		Pairs                             bool
		Keeps                             bool
	}{Module: module, Pairs: len(m.ManyToMany) > 0, Keeps: len(m.Keeps) > 0 || slices.ContainsFunc(m.Entities, func(e *model.Entity) bool {
		return len(model.SelfLinks(e)) > 0 || m.SelfPairs(e) != nil
	})}
	if e := m.SignIn; e != nil {
		data.SignIn, data.Field, data.Table, data.Key = words(e.Name), ident(e.SignIn), ident(e.Plural), lower(e.SignIn)
	}
	for _, e := range m.Entities {
		data.Factories = append(data.Factories, w.factory(e))
	}
	var out bytes.Buffer
	out.WriteString(Header + "\n")
	if err := template.Must(template.New("tests").Parse(harnessSource)).ExecuteTemplate(&out, "harness", data); err != nil {
		return err
	}
	src, err := format.Source(out.Bytes())
	if err != nil {
		return fmt.Errorf("test helpers: %w", err)
	}
	files["tests/vof_harness_gen_test.go"] = src
	files[coveragePath] = w.need.report()
	return nil
}
