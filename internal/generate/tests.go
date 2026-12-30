package generate

import (
	"bytes"
	"fmt"
	"go/format"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"vof/internal/model"
	"vof/internal/parser"
)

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
	body []string // the test's lines after setup
}

// writer derives the tests from the model.
type writer struct {
	m       *model.Model
	byName  map[string]*model.Entity
	cases   []string // finished functions of the current file
	names   map[string]bool
	skipped []string
}

func (w *writer) scene() *scene {
	s := &scene{w: w, used: map[*obj]bool{}}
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
	for _, r := range o.entity.Rules {
		theirs := o.links[r.Link.Name]
		if theirs == nil {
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
	// Records nothing points at still need making.
	for _, o := range s.all {
		if o != s.me {
			emit(o)
		}
	}
	if s.me != nil {
		emit(s.me)
	}
	for i, line := range lines {
		name, made, ok := strings.Cut(line, "\x00")
		if !ok {
			continue
		}
		lines[i] = made
		if slices.ContainsFunc(s.all, func(o *obj) bool { return o.name == name && s.used[o] }) {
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

// test finishes one function. A name used twice gets a number.
func (w *writer) test(s *scene, name, comment string, signIn bool) {
	base := name
	for i := 2; w.names[name]; i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	w.names[name] = true
	lines := append([]string{"a := start(t)"}, s.setup(signIn)...)
	lines = append(lines, s.body...)
	w.cases = append(w.cases, fmt.Sprintf("// %s\nfunc Test%s(t *testing.T) {\n\t%s\n}\n",
		comment, name, strings.Join(lines, "\n\t")))
}

// skip records a case that was not written, so nobody thinks it passed.
func (w *writer) skip(format string, args ...any) {
	note := fmt.Sprintf(format, args...)
	if !slices.Contains(w.skipped, note) {
		w.skipped = append(w.skipped, note)
	}
}

const notTested = "// Not tested: "

// Untested lists what the generated tests leave out, as "scenario: reason".
func Untested(files map[string][]byte) []string {
	var out []string
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasPrefix(path, "tests/") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path, "tests/"), "_gen_test.go")
		for line := range strings.Lines(string(files[path])) {
			if reason, ok := strings.CutPrefix(line, notTested); ok {
				out = append(out, strings.ReplaceAll(name, "_", "-")+": "+strings.TrimSpace(reason))
			}
		}
	}
	return out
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

// sample is a good value for a request, as a Go expression.
func sample(f parser.Field) string {
	switch f.Type {
	case "email":
		return `"new@example.com"`
	case "number":
		return "7"
	case "yes-no":
		return "true"
	case "date":
		return `"2027-02-01"`
	case "datetime":
		return `"2027-02-01T10:00:00Z"`
	case "time":
		return `"00:02:00"`
	case "enums":
		return strconv.Quote(f.Values[len(f.Values)-1])
	}
	return fmt.Sprintf("fit(%q, %d, %d)", "New "+f.Name, limit(f.AtLeast), limit(f.AtMost))
}

// comparable fields read back from the database as the text that was sent.
func comparableField(f parser.Field) bool {
	return !f.Unique && slices.Contains([]string{"text", "email", "enums", "number", "date"}, f.Type)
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
		case "yes-no":
			value = "false"
		case "date", "datetime":
			value = "someTime()"
		case "time":
			value = "anHour"
		case "enums":
			first := f.Values[0]
			if f.Default != nil {
				first = *f.Default
			}
			value = strconv.Quote(first)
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
			if rule.Link.Name == r.Name {
				with = fmt.Sprintf("row{%q: values[%q]}", snake(rule.Theirs.Name)+"_id", snake(rule.Shared.Name)+"_id")
			}
		}
		missing(snake(r.Name)+"_id", fmt.Sprintf("a.new%s(%s)", exported(r.Target), with))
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

// tests adds a test file for every scenario, and the helpers they share.
func tests(m *model.Model, module string, files map[string][]byte) error {
	w := &writer{m: m, byName: map[string]*model.Entity{}, names: map[string]bool{}}
	for _, e := range m.Entities {
		w.byName[e.Name] = e
	}
	for _, e := range m.Entities {
		if w.required(e, nil) {
			files["tests/all_scenarios_gen_test.go"] = []byte(Header + "\n" + notTested +
				"anything: required links form a loop, so no record can be set up first\n\npackage tests\n")
			return nil
		}
	}

	done := func(scenario string) error {
		if len(w.cases) == 0 && len(w.skipped) == 0 {
			return nil
		}
		var out bytes.Buffer
		out.WriteString(Header + "\n// From the " + scenario + " scenario.\n")
		for _, note := range w.skipped {
			out.WriteString(notTested + note + "\n")
		}
		out.WriteString("\npackage tests\n\n")
		if len(w.cases) > 0 {
			code := strings.Join(w.cases, "\n")
			out.WriteString("import (\n")
			for _, pkg := range []string{"fmt", "slices", "strings", "testing"} {
				if pkg == "testing" || strings.Contains(code, pkg+".") {
					out.WriteString(strconv.Quote(pkg) + "\n")
				}
			}
			out.WriteString(")\n\n" + code)
		}
		path := "tests/" + snake(scenario) + "_gen_test.go"
		src, err := format.Source(out.Bytes())
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		files[path] = src
		w.cases, w.skipped = nil, nil
		return nil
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
	for _, r := range m.Reactions {
		w.reaction(r)
		if err := done(r.Name); err != nil {
			return err
		}
	}

	data := struct {
		Module, SignIn, Field, Table, Key string
		Factories                         []string
	}{Module: module}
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
	return nil
}
