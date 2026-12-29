package generate

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"slices"
	"strings"
	"text/template"

	"kahn/internal/model"
	"kahn/internal/parser"
)

// The data each template needs. One "store" exists per entity the app touches.
type appData struct {
	Module string
	Stores []*store
	SignIn *signIn // nil when nothing authenticates
	Tx     bool    // a scenario needs a transaction
}

type store struct {
	Name, File, Var  string // User, user, users
	Create           *create
	Exists           bool // another entity checks that this one exists
	Table            string
	Getters, Setters []linkMethod // read and set this table's links
	SignIn           *signIn      // set on the entity that authenticates
}

type signIn struct {
	Name, Var            string // User, users
	Field, Query, Column string // email, the lookup, user_id
}

type linkMethod struct{ Method, Query string }

type create struct {
	Method, Inner, Path   string // CreateUser, createUser, /users
	Columns, Placeholders string
	Inputs                []input
	Uniques               []unique
	Links                 []link
	ResponseDates         bool
	Password              string // the caller's key, or empty
	Current               string // CurrentUserID, or empty when open to all
	Check                 *check
	Adds                  []add
	Tx                    bool
	Deps                  []dep // other stores the service uses
}

type check struct {
	Method, Dep, Fails, Message string
}

type add struct{ Method, Dep string }

type dep struct{ Var, Target string }

type input struct {
	Name, JSON, Kind string // Name, name, text
	Optional         bool
	AtLeast, AtMost  int // 0 means no limit
}

type unique struct {
	Name, Constraint, Message, Query string
	Optional                         bool
}

type link struct {
	Name, Target, Dep, Message, Constraint string // OrganizationID, Organization, organizations
	Optional                               bool
}

// Type is the Go type in the domain and service structs.
func (i input) Type() string {
	kind := goTypes[i.Kind]
	if i.Optional {
		return "*" + kind
	}
	return kind
}

// Raw is the type read from JSON, where nil shows that a value is missing.
func (i input) Raw() string {
	switch {
	case i.Kind == "number" && i.Name != "":
		return "*int64"
	case i.Kind == "yes-no":
		return "*bool"
	case i.Optional:
		return "*string"
	}
	return "string"
}

func (i input) IsText() bool { return i.Kind == "text" || i.Kind == "email" }

// lower turns first-name into firstName and organization-id into organizationId.
func lower(name string) string {
	words := strings.Split(name, "-")
	for i := 1; i < len(words); i++ {
		words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
	}
	return strings.Join(words, "")
}

func collect(m *model.Model) []*store {
	stores := map[string]*store{}
	byName := map[string]*model.Entity{}
	for _, e := range m.Entities {
		byName[e.Name] = e
	}
	get := func(e *model.Entity) *store {
		if stores[e.Name] == nil {
			stores[e.Name] = &store{Name: exported(e.Name), File: snake(e.Name),
				Var: lower(e.Plural), Table: ident(e.Plural)}
		}
		return stores[e.Name]
	}

	if e := m.SignIn; e != nil {
		s := get(e)
		match := ident(e.SignIn) + " = $1"
		if slices.ContainsFunc(e.Fields, func(f parser.Field) bool { return f.Name == e.SignIn && f.Type == "email" }) {
			match = "lower(" + ident(e.SignIn) + ") = lower($1)"
		}
		s.SignIn = &signIn{Name: s.Name, Var: s.Var, Field: lower(e.SignIn), Column: snake(e.Name) + "_id",
			Query: fmt.Sprintf("SELECT id, password_hash FROM %s WHERE %s", s.Table, match)}
	}

	for _, c := range m.Creates {
		e := c.Entity
		out := &create{Method: exported(c.Name), Path: "/" + e.Plural, Password: c.Password}
		out.Inner = strings.ToLower(out.Method[:1]) + out.Method[1:]
		var columns, values []string
		column := func(name string) {
			columns = append(columns, name)
			values = append(values, fmt.Sprintf("$%d", len(columns)))
		}
		// use returns the service's name for another entity's store.
		use := func(other *model.Entity) string {
			target := get(other)
			if other.Name == e.Name {
				return "store"
			}
			if !slices.ContainsFunc(out.Deps, func(d dep) bool { return d.Var == target.Var }) {
				out.Deps = append(out.Deps, dep{target.Var, target.Name})
			}
			return target.Var
		}

		for _, f := range c.Fields {
			in := newInput(f.Field)
			in.JSON = cmp.Or(f.Key, in.JSON)
			out.Inputs = append(out.Inputs, in)
			out.ResponseDates = out.ResponseDates || f.Type == "date"
			column(ident(f.Name))
			if !f.Unique {
				continue
			}
			match := ident(f.Name) + " = $1"
			if f.Type == "email" {
				match = "lower(" + ident(f.Name) + ") = lower($1)"
			}
			out.Uniques = append(out.Uniques, unique{
				Name:       in.Name,
				Constraint: snake(e.Plural) + "_" + snake(f.Name) + "_key",
				Message: fmt.Sprintf("%s %s with this %s already exists",
					strings.ToUpper(article(e.Name)[:1])+article(e.Name)[1:], words(e.Name), cmp.Or(f.Key, words(f.Name))),
				Query:    fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s)", ident(e.Plural), match),
				Optional: f.Optional,
			})
		}

		for _, r := range c.References {
			target := get(byName[r.Target])
			target.Exists = true
			col := snake(r.Target) + "_id"
			name := exported(r.Target + "-id")
			out.Inputs = append(out.Inputs, input{Name: name, JSON: cmp.Or(r.Key, lower(r.Target+"-id")),
				Kind: "number", Optional: r.Optional})
			column(col)
			out.Links = append(out.Links, link{
				Name: name, Target: target.Name, Dep: use(byName[r.Target]),
				Message:    "the " + words(r.Target) + " does not exist",
				Constraint: snake(e.Plural) + "_" + col + "_fkey",
				Optional:   r.Optional,
			})
		}
		if c.Password != "" {
			column("password_hash")
		}

		if c.NeedsSignIn() {
			out.Current = "Current" + exported(m.SignIn.Name+"-id")
		}
		if ch := c.Check; ch != nil {
			holder := get(m.SignIn)
			col := snake(ch.Target) + "_id"
			method := exported(ch.Target) + "Of"
			holder.Getters = append(holder.Getters, linkMethod{method,
				fmt.Sprintf("SELECT %s FROM %s WHERE id = $1 FOR UPDATE", col, holder.Table)})
			fails := "== nil"
			if ch.Absent {
				fails = "!= nil"
			}
			out.Check = &check{method, use(m.SignIn), fails, ch.Message}
		}
		for _, holderEntity := range c.Adds {
			holder := get(holderEntity)
			method := "Set" + exported(e.Name)
			holder.Setters = append(holder.Setters, linkMethod{method,
				fmt.Sprintf("UPDATE %s SET %s_id = $2 WHERE id = $1", holder.Table, snake(e.Name))})
			out.Adds = append(out.Adds, add{method, use(holderEntity)})
		}

		out.Tx = out.Check != nil || len(out.Adds) > 0
		out.Columns, out.Placeholders = strings.Join(columns, ", "), strings.Join(values, ", ")
		get(e).Create = out
	}

	var list []*store
	for _, e := range m.Entities {
		if s := stores[e.Name]; s != nil {
			// Two scenarios can ask for the same method.
			s.Getters = unrepeated(s.Getters)
			s.Setters = unrepeated(s.Setters)
			list = append(list, s)
		}
	}
	return list
}

func unrepeated(methods []linkMethod) []linkMethod {
	slices.SortFunc(methods, func(a, b linkMethod) int { return cmp.Compare(a.Method, b.Method) })
	return slices.Compact(methods)
}

func newInput(f parser.Field) input {
	in := input{Name: exported(f.Name), JSON: lower(f.Name), Kind: f.Type, Optional: f.Optional}
	if f.AtLeast != nil {
		in.AtLeast = *f.AtLeast
	}
	if f.AtMost != nil {
		in.AtMost = *f.AtMost
	}
	return in
}

// app adds the layers that serve the create scenarios.
func app(m *model.Model, module string, files map[string][]byte) error {
	data := appData{Module: module, Stores: collect(m)}
	for _, s := range data.Stores {
		if s.SignIn != nil {
			data.SignIn = s.SignIn
		}
		if s.Create != nil && s.Create.Tx {
			data.Tx = true
		}
	}

	render := func(path, name string, value any) error {
		var out bytes.Buffer
		out.WriteString(Header + "\n")
		if err := templates.ExecuteTemplate(&out, name, value); err != nil {
			return err
		}
		src, err := format.Source(out.Bytes())
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		files[path] = src
		return nil
	}

	shared := map[string]string{
		"internal/domain/errors_gen.go":   "errors",
		"internal/handler/respond_gen.go": "respond",
		"internal/dac/kahn_tx_gen.go":     "dac-tx",
		"internal/dal/kahn_tx_gen.go":     "dal-tx",
		"cmd/app/main_gen.go":             "main",
	}
	if data.SignIn != nil {
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			shared["internal/"+layer+"/kahn_auth_gen.go"] = layer + "-auth"
		}
	}
	for path, name := range shared {
		if err := render(path, name, data); err != nil {
			return err
		}
	}

	for _, s := range data.Stores {
		value := struct {
			*store
			Module      string
			DomainDates bool
		}{s, module, s.Create != nil && slices.ContainsFunc(s.Create.Inputs,
			func(i input) bool { return i.Kind == "date" })}

		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			if s.Create == nil && (layer == "service" || layer == "handler") {
				continue
			}
			if err := render("internal/"+layer+"/"+s.File+"_gen.go", layer, value); err != nil {
				return err
			}
		}
	}
	return nil
}

var templates = template.Must(template.New("app").Parse(source))

// Go raw strings cannot hold a backquote, so templates use "~".
func replaceTildes(s string) string { return strings.ReplaceAll(s, "~", "`") }
