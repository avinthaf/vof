package generate

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"vof/internal/model"
	"vof/internal/parser"
)

// The data each template needs. One "store" exists per entity the app touches.
type appData struct {
	Module     string
	Stores     []*store
	SignIn     *signIn // nil when nothing authenticates
	Reactions  []*reaction
	Lists      bool // some "get" file exists
	Pairings   []*pairingData
	Singles    []*singleData
	Rosters    []*rosterData
	Enrolments []*enrolData
	Keeps      []keepData
	History    bool // the database records changes, so it needs the actor
	Tx         bool // a scenario needs a transaction
}

type store struct {
	Name, File, Var string // User, user, users
	Create          *create
	Delete          *remove
	Update          *update
	Deps            []dep       // other stores the service uses
	Triggers        []*trigger  // events its requests save
	Inserts         []*reaction // records that "when" files create
	List            *list

	Pairs    []selfMethod // save pairs of two records of this kind
	Tx       bool
	Exists   bool
	Rules    []blocker // rules a new record can break
	PgErrors bool      // the store reads constraint names // another entity checks that this one exists
	Table    string
	Getters  []getter // read this table's links
	Members  []member
	Values   []member // set one value
	Joins    []join
	Setters  []linkMethod // set them
	Texts    []linkMethod // read a value for a message
	SignIn   *signIn      // set on the entity that authenticates
}

// UniqueTimes reports whether a uniqueness lookup takes a time.
func (s *store) UniqueTimes() bool {
	var all []unique
	if s.Create != nil {
		all = append(all, s.Create.Uniques...)
	}
	if s.Update != nil {
		all = append(all, s.Update.Uniques...)
	}
	return slices.ContainsFunc(all, func(u unique) bool { return strings.HasPrefix(u.Type, "time.") })
}

type signIn struct {
	Name, Var            string // User, users
	Field, Query, Column string // email, the lookup, user_id
}

type linkMethod struct {
	Method, Query string
	Rules         []blocker // rules this change can break
}

type getter struct {
	Method, Query string
	Lock          bool
}

type create struct {
	Method, Inner, Path   string // CreateUser, createUser, /users
	Columns, Placeholders string
	Args                  []string // record fields, in column order
	Inputs                []input  // what the caller sends
	Outputs               []input  // what the reply holds
	Defaults              []assign // fields the caller cannot send
	Uniques               []unique
	Links                 []link
	Password              string // the caller's key, or empty
	Current               string // CurrentUserID, or empty when open to all
	Checks                []check
	Invariants            []invariant // the entity's rules
	Members               []check     // memberships, checked once the links exist
	Own                   []own       // links of the new record, from the session
	Adds                  []add       // links set after saving
	Extra                 []input     // sent, but not stored on the record
	Musts, Code           []string    // which extras go together, and what saves them
	Tx                    bool
}

type remove struct {
	Method, Inner, Path string // DeleteTask, deleteTask, /tasks/{id}
	Table               string
	Current             string
	Checks              []check
	Blockers            []blocker // links that stop the delete
}

type update struct {
	Method, Inner, Path string // UpdateTask, updateTask, /tasks/{id}
	Current             string
	Fields              []input // what a caller may send
	Outputs             []input // the whole record
	Grants              []grant
	Uniques             []unique
	Links               []link
	Invariants          []invariant
	Query, Save         string   // read and write the record
	Scan, Args          []string // record fields, in column order
	Dates, Times        bool     // which imports the code needs
	Extra               []input  // sent, but not stored on the record
	Musts, Code         []string // which extras go together, and what saves them
}

// grant is one block of an update: who may change what.
type grant struct {
	Label  string // the block's name, or empty
	Names  string // Go strings: the keys a caller may send
	Checks []condition
}

// condition is one check of a grant. It sets "passed".
type condition struct {
	Setup   string // Go code that sets passed
	Lookups []lookup
	Error   string // a Go expression
	First   bool
}

// blocker turns a broken constraint into a message.
type blocker struct{ Constraint, Message string }

type assign struct{ Name, Value, Kind string }

// check is one "if" in the service.
// option is one way to pass a membership check.
type option struct {
	Dep, Holds, Value string
	Not               bool
	Call              string // set once the arguments are known
}

type check struct {
	Allow              []option // a membership check passes when any of these does
	Record             string   // the deleted record's getter
	Self               bool     // the record must point at the signed-in one
	Method, Dep, Fails string   // the "has" form
	Sent               string   // the input compared by "belongs to"
	SentDep, SentOf    string
	SentOptional       bool
	Lookups            []lookup
	Message            string // a Go expression
	// The membership form asks the group's store about a pair.
	Holds, Value, Group string // UserHasRole, "admin", the input's field
}

// invariant is a rule the service checks before saving.
type invariant struct {
	When        string // skips the rule while a link is empty, or ""
	Dep, Method string // reads the other record's link
	ID, Want    string // whose link to read, and what it must equal
	Message     string
	// Holds is set for a membership rule. Value is what the pair must have.
	Holds, Value string
}

type lookup struct{ Var, Dep, Method string }

type own struct {
	Name, Dep, Method string // Method is empty for the signed-in record itself
	Optional          bool
}

type add struct {
	Value       string // a Go string to store, instead of the new ID
	Method, Dep string
	// NewFirst passes the new record's ID before the signed-in one.
	NewFirst bool
}

type dep struct{ Var, Target string }

type input struct {
	Name, JSON, Kind string // Name, name, text
	Optional         bool   // the stored value may be empty
	Skippable        bool   // the caller may leave it out
	AtLeast, AtMost  int    // 0 means no limit
	Values           []string
	Default          string // a Go literal, or empty
}

type unique struct {
	Name, Constraint, Message, Query string
	Type                             string // the Go type of the value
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
	switch i.Kind {
	case "number":
		return "*int64"
	case "yes-no":
		return "*bool"
	}
	return "*string"
}

// Read is the Go type the JSON value has.
func (i input) Read() string { return strings.TrimPrefix(i.Raw(), "*") }

// Formatted values are written as text in the reply.
func (i input) Formatted() bool { return i.Kind == "date" || i.Kind == "datetime" || i.Kind == "time" }

// Format writes the Go code that turns a value into that text.
func (i input) Format(value string) string {
	switch i.Kind {
	case "date":
		return value + ".Format(time.DateOnly)"
	case "datetime":
		return value + ".UTC().Format(time.RFC3339Nano)"
	}
	return "formatSpan(" + value + ")"
}

// Sent is the type in the reply.
func (i input) Sent() string {
	if !i.Formatted() {
		return i.Type()
	}
	if i.Optional {
		return "*string"
	}
	return "string"
}

func (i input) IsText() bool { return i.Kind == "text" || i.Kind == "email" }

// Required text may not be sent as "".
func (i input) NotEmpty() bool { return !i.Skippable && i.Raw() == "*string" }

// Choices lists an enum's values as Go arguments.
func (i input) Choices() string {
	var out []string
	for _, v := range i.Values {
		out = append(out, fmt.Sprintf("%q", v))
	}
	return strings.Join(out, ", ")
}

// lower turns first-name into firstName and organization-id into organizationId.
func lower(name string) string {
	words := strings.Split(name, "-")
	for i := 1; i < len(words); i++ {
		words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
	}
	return strings.Join(words, "")
}

func collect(m *model.Model) ([]*store, []*reaction) {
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

	// use returns the service's name for another entity's store.
	use := func(e, other *model.Entity) string {
		owner, target := get(e), get(other)
		if other.Name == e.Name {
			return "store"
		}
		if !slices.ContainsFunc(owner.Deps, func(d dep) bool { return d.Var == target.Var }) {
			owner.Deps = append(owner.Deps, dep{target.Var, target.Name})
		}
		return target.Var
	}
	// read adds a method that reads one link of an entity's table.
	read := func(holder *model.Entity, r model.Reference, lock bool) string {
		s := get(holder)
		method, tail := exported(r.Name)+"Of", " FOR SHARE"
		if lock {
			method, tail = "Lock"+method, " FOR UPDATE"
		}
		s.Getters = append(s.Getters, getter{method, fmt.Sprintf("SELECT %s_id FROM %s WHERE id = $1%s",
			snake(r.Name), s.Table, tail), lock})
		return method
	}
	// build turns one check into what the service template needs.
	build := func(e *model.Entity, ch *model.Check, changes bool) check {
		var one check
		if len(ch.Holds) > 0 {
			// The caller adds these. Only the message is read here.
		} else if ch.Member != nil {
			group := byName[ch.Member.Group]
			for _, member := range ch.Any() {
				one.Allow = append(one.Allow, option{Dep: use(e, group), Holds: holds(m, member, get(group)),
					Value: member.Value, Not: member.Nobody})
			}
			if ch.Named != nil {
				one.Group = exported(ch.Named.Name + "-id")
			}
		} else if ch.Record != nil {
			one.Record = read(e, *ch.Record, false)
			one.Self = ch.Self
			if !ch.Self {
				one.Method = read(m.SignIn, ch.Mine, false)
				one.Dep = use(e, m.SignIn)
			}
		} else {
			one.Method = read(m.SignIn, ch.Mine, changes)
			one.Dep = use(e, m.SignIn)
			one.Fails = "== nil"
			if ch.Absent {
				one.Fails = "!= nil"
			}
		}
		if ch.Sent != nil {
			other := byName[ch.Sent.Target]
			one.Sent = exported(ch.Sent.Name + "-id")
			one.SentOf = read(other, ch.Theirs, false)
			one.SentDep = use(e, other)
			one.SentOptional = ch.Sent.Optional
		}
		var pieces []string
		for _, part := range ch.Message {
			if part.Field == "" {
				pieces = append(pieces, fmt.Sprintf("%q", part.Text))
				continue
			}
			holder := get(m.SignIn)
			method, query := "Current", ""
			if r := part.Through; r == nil {
				method += holder.Name
				query = fmt.Sprintf("SELECT COALESCE(%s::text, '') FROM %s WHERE id = $1",
					ident(part.Field), holder.Table)
			} else {
				method += exported(r.Name)
				query = fmt.Sprintf("SELECT COALESCE(t.%s::text, '') FROM %s m JOIN %s t ON t.id = m.%s_id WHERE m.id = $1",
					ident(part.Field), holder.Table, ident(byName[r.Target].Plural), snake(r.Name))
			}
			method += exported(part.Field)
			holder.Texts = append(holder.Texts, linkMethod{Method: method, Query: query})
			name := fmt.Sprintf("text%d", len(one.Lookups))
			one.Lookups = append(one.Lookups, lookup{name, use(e, m.SignIn), method})
			pieces = append(pieces, name)
		}
		one.Message = strings.Join(pieces, " + ")
		return one
	}

	// keeps turns an entity's rules into service checks.
	keeps := func(e *model.Entity) []invariant {
		var out []invariant
		for _, r := range e.Rules {
			other := byName[r.Link.Target]
			one := invariant{Message: r.Message}
			if r.Member != nil {
				group := byName[r.Member.Group]
				one.Holds, one.Value = holds(m, r.Member, get(group)), r.Member.Value
				one.Dep = use(e, group)
			} else {
				one.Dep, one.Method = use(e, other), read(other, r.Theirs, false)
			}
			var when []string
			value := func(ref model.Reference) string {
				field := "record." + exported(ref.Name+"-id")
				if !ref.Optional {
					return field
				}
				when = append(when, field+" != nil")
				return "*" + field
			}
			one.ID, one.Want = value(r.Link), value(r.Shared)
			one.When = strings.Join(when, " && ")
			out = append(out, one)
		}
		return out
	}

	for _, c := range m.Creates {
		e := c.Entity
		out := &create{Method: exported(c.Name), Path: "/" + e.Plural, Password: c.Password}
		out.Inner = strings.ToLower(out.Method[:1]) + out.Method[1:]
		column := func(name, field string) {
			if out.Columns != "" {
				out.Columns += ", "
				out.Placeholders += ", "
			}
			out.Columns += name
			out.Args = append(out.Args, field)
			out.Placeholders += fmt.Sprintf("$%d", len(out.Args))
		}

		for _, f := range e.Fields {
			column(ident(f.Name), "record."+exported(f.Name))
			stored := newInput(f)
			i := slices.IndexFunc(c.Fields, func(x model.Field) bool { return x.Name == f.Name })
			if i < 0 {
				if f.Type != "secret" { // never sent back
					out.Outputs = append(out.Outputs, stored)
				}
				if stored.Default != "" {
					value := stored.Default
					if f.Optional {
						value = "new(" + value + ")"
					}
					out.Defaults = append(out.Defaults, assign{stored.Name, value, f.Type})
				}
				continue
			}
			sent := c.Fields[i]
			stored.JSON = cmp.Or(sent.Key, stored.JSON)
			stored.Skippable = sent.Skippable
			out.Inputs = append(out.Inputs, stored)
			out.Outputs = append(out.Outputs, stored)
			if !f.Unique {
				continue
			}
			match := ident(f.Name) + " = $1"
			if f.Type == "email" {
				match = "lower(" + ident(f.Name) + ") = lower($1)"
			}
			out.Uniques = append(out.Uniques, unique{
				Name:       stored.Name,
				Type:       goTypes[f.Type],
				Constraint: snake(e.Plural) + "_" + snake(f.Name) + "_key",
				Message: fmt.Sprintf("%s %s with this %s already exists",
					strings.ToUpper(article(e.Name)[:1])+article(e.Name)[1:], words(e.Name),
					cmp.Or(sent.Key, words(f.Name))),
				Query:    fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s)", ident(e.Plural), match),
				Optional: f.Optional,
			})
		}

		for _, r := range e.References {
			col := snake(r.Name) + "_id"
			name := exported(r.Name + "-id")
			column(col, "record."+name)
			stored := input{Name: name, JSON: lower(r.Name + "-id"), Kind: "number", Optional: r.Optional}
			i := slices.IndexFunc(c.References, func(x model.Link) bool { return x.Name == r.Name })
			if i < 0 {
				out.Outputs = append(out.Outputs, stored)
				continue
			}
			sent := c.References[i]
			stored.JSON = cmp.Or(sent.Key, stored.JSON)
			stored.Skippable = sent.Skippable
			out.Inputs = append(out.Inputs, stored)
			out.Outputs = append(out.Outputs, stored)
			target := get(byName[r.Target])
			target.Exists = true
			out.Links = append(out.Links, link{
				Name: name, Target: target.Name, Dep: use(e, byName[r.Target]),
				Message:    "the " + words(r.Name) + " does not exist",
				Constraint: snake(e.Plural) + "_" + col + "_fkey",
				Optional:   r.Optional,
			})
		}
		if c.Password != "" {
			column("password_hash", "passwordHash")
		}

		if c.NeedsSignIn() {
			out.Current = "Current" + exported(m.SignIn.Name+"-id")
		}
		for _, o := range c.Own {
			set := own{Name: exported(o.Name + "-id"), Optional: o.Optional}
			if o.Through != nil {
				set.Method = read(m.SignIn, *o.Through, false)
				set.Dep = use(e, m.SignIn)
			}
			out.Own = append(out.Own, set)
		}
		for _, ch := range c.Checks {
			if len(ch.Holds) > 0 {
				one := build(e, ch, false)
				holder := get(m.SignIn)
				for _, h := range ch.Holds {
					method, query := valueQuestion(holder, h)
					holder.Members = append(holder.Members, member{method, query, true})
					dep := use(e, m.SignIn)
					one.Allow = append(one.Allow, option{Dep: dep, Holds: method, Value: h.Value, Not: h.Nobody,
						Call: fmt.Sprintf("s.%s.%s(ctx, in.%s, %q)", dep, method, out.Current, h.Value)})
				}
				out.Members = append(out.Members, one)
				continue
			}
			// Lock the row only when this request goes on to change it.
			changes := slices.ContainsFunc(c.Back, func(b model.Back) bool { return b.Reference.Name == ch.Mine.Name })
			if ch.Member != nil {
				one := build(e, ch, false)
				called(one.Allow, "in."+one.Group, "in."+out.Current)
				out.Members = append(out.Members, one)
				continue
			}
			out.Checks = append(out.Checks, build(e, ch, changes))
		}
		for _, b := range c.Back {
			holder := get(m.SignIn)
			method := "Set" + exported(b.Reference.Name)
			holder.Setters = append(holder.Setters, linkMethod{Rules: broken(m, m.SignIn, b.Reference.Name), Method: method, Query: fmt.Sprintf("UPDATE %s SET %s_id = $2 WHERE id = $1", holder.Table, snake(b.Reference.Name))})
			out.Adds = append(out.Adds, add{Method: method, Dep: use(e, m.SignIn)})
		}
		for _, j := range c.Joins {
			out.Adds = append(out.Adds, joins(m, j, e, get(e)))
		}
		for _, set := range c.Sets {
			holder := get(m.SignIn)
			method := "Set" + exported(set.Field.Name) + "Value"
			holder.Values = append(holder.Values, member{Method: method,
				Query: fmt.Sprintf(
					"UPDATE %s SET %s = $2 WHERE id = $1", holder.Table, ident(set.Field.Name))})
			out.Adds = append(out.Adds, add{Method: method, Dep: use(e, m.SignIn), Value: strconv.Quote(set.Value)})
		}

		for _, r := range e.Rules {
			get(e).Rules = append(get(e).Rules, blocker{ruleConstraint(e, r), r.Message})
		}

		out.Invariants = keeps(e)

		// A rule reads and then saves, so both must share a transaction.
		out.Tx = c.NeedsSignIn() || len(e.Rules) > 0
		owner := get(e)
		if c.Self != nil {
			one := selfRequestOf(e, c.Self, "record.ID")
			out.Extra, out.Musts, out.Code, out.Tx = one.Inputs, one.Musts, one.Code, true
			owner.Pairs, owner.Exists = append(owner.Pairs, one.Method), true
		}
		owner.Create, owner.Tx = out, owner.Tx || out.Tx
	}

	for _, u := range m.Updates {
		e := u.Entity
		out := &update{Method: exported(u.Name), Path: "/" + e.Plural + "/{id}"}
		out.Inner = strings.ToLower(out.Method[:1]) + out.Method[1:]
		if u.NeedsSignIn() {
			out.Current = "current" + exported(m.SignIn.Name+"-id")
		}

		var columns, sets []string
		// column adds one stored value, and reports whether callers may send it.
		column := func(name, col string, stored input) bool {
			columns = append(columns, col)
			out.Scan = append(out.Scan, "&record."+stored.Name)
			out.Args = append(out.Args, "record."+stored.Name)
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(columns)+1))
			out.Outputs = append(out.Outputs, stored)
			if !u.Sends(name) {
				return false
			}
			out.Fields = append(out.Fields, stored)
			out.Dates = out.Dates || stored.Kind == "date" || stored.Kind == "datetime"
			out.Times = out.Times || stored.Formatted()
			return true
		}
		for _, f := range shown(e.Fields) {
			stored := newInput(f)
			if !column(f.Name, ident(f.Name), stored) || !f.Unique {
				continue
			}
			match := ident(f.Name) + " = $1"
			if f.Type == "email" {
				match = "lower(" + ident(f.Name) + ") = lower($1)"
			}
			out.Uniques = append(out.Uniques, unique{
				Name:       stored.Name,
				Type:       goTypes[f.Type],
				Constraint: snake(e.Plural) + "_" + snake(f.Name) + "_key",
				Message: fmt.Sprintf("%s %s with this %s already exists",
					strings.ToUpper(article(e.Name)[:1])+article(e.Name)[1:], words(e.Name), words(f.Name)),
				Query:    fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s AND id <> $2)", ident(e.Plural), match),
				Optional: f.Optional,
			})
		}
		for _, r := range e.References {
			col := snake(r.Name) + "_id"
			stored := input{Name: exported(r.Name + "-id"), JSON: lower(r.Name + "-id"), Kind: "number", Optional: r.Optional}
			if !column(r.Name, col, stored) {
				continue
			}
			target := get(byName[r.Target])
			target.Exists = true
			out.Links = append(out.Links, link{
				Name: stored.Name, Target: target.Name, Dep: use(e, byName[r.Target]),
				Message:    "the " + words(r.Name) + " does not exist",
				Constraint: snake(e.Plural) + "_" + col + "_fkey",
				Optional:   r.Optional,
			})
		}
		out.Query = fmt.Sprintf("SELECT %s FROM %s WHERE id = $1 FOR UPDATE", strings.Join(columns, ", "), ident(e.Plural))
		out.Save = fmt.Sprintf("UPDATE %s SET %s WHERE id = $1", ident(e.Plural), strings.Join(sets, ", "))
		out.Invariants = keeps(e)

		if j := grantSelf(u); j != nil {
			one := selfRequestOf(e, j, "id")
			out.Extra, out.Musts, out.Code = one.Inputs, one.Musts, one.Code
			owner := get(e)
			owner.Pairs, owner.Exists = append(owner.Pairs, one.Method), true
		}

		for i, g := range u.Grants {
			one := grant{Label: cmp.Or(g.Label, fmt.Sprintf("Grant %d", i+1))}
			var keys []string
			for _, field := range out.Fields {
				if slices.ContainsFunc(g.Names, func(n string) bool {
					return exported(n) == field.Name || exported(n+"-id") == field.Name
				}) {
					keys = append(keys, fmt.Sprintf("%q", field.JSON))
				}
			}
			if g.Self != nil {
				for _, x := range out.Extra {
					keys = append(keys, fmt.Sprintf("%q", x.JSON))
				}
			}
			one.Names = strings.Join(keys, ", ")
			for j, ch := range g.Checks {
				one.Checks = append(one.Checks, grantCheck(build(e, ch, false), ch, out.Current, j == 0))
			}
			out.Grants = append(out.Grants, one)
		}
		owner := get(e)
		owner.Update, owner.Tx = out, true
	}

	for _, d := range m.Deletes {
		e := d.Entity
		out := &remove{Method: exported(d.Name), Path: "/" + e.Plural + "/{id}", Table: ident(e.Plural)}
		out.Inner = strings.ToLower(out.Method[:1]) + out.Method[1:]
		if d.NeedsSignIn() {
			out.Current = "current" + exported(m.SignIn.Name+"-id")
		}
		for _, ch := range d.Checks {
			out.Checks = append(out.Checks, build(e, ch, false))
		}
		// A record removed along with this one can be blocked too.
		for _, gone := range removed(m, e) {
			for _, child := range m.Entities {
				for _, r := range child.References {
					if r.Target == gone.Name && r.OnDelete == "block" {
						out.Blockers = append(out.Blockers, blocker{
							Constraint: snake(child.Plural) + "_" + snake(r.Name) + "_id_fkey",
							Message:    fmt.Sprintf("this %s still has %s", words(e.Name), words(child.Plural)),
						})
					}
				}
			}
			for _, child := range m.Entities {
				for _, r := range child.Rules {
					if r.Shared.Target == gone.Name {
						out.Blockers = append(out.Blockers, blocker{ruleConstraint(child, r),
							fmt.Sprintf("this %s still has %s", words(e.Name), words(child.Plural))})
					}
				}
			}
		}
		owner := get(e)
		owner.Delete, owner.Tx = out, true
	}

	reactions := react(m, stores, byName, get, use)
	lists(m, byName, get, use, read, build)

	var list []*store
	for _, e := range m.Entities {
		if s := stores[e.Name]; s != nil {
			// Two scenarios can ask for the same method.
			s.Getters = unrepeated(s.Getters, func(g getter) string { return g.Method })
			s.Setters = unrepeated(s.Setters, func(l linkMethod) string { return l.Method })
			s.Members = unrepeated(s.Members, func(x member) string { return x.Method })
			s.Values = unrepeated(s.Values, func(x member) string { return x.Method })
			s.Pairs = unrepeated(s.Pairs, func(x selfMethod) string { return x.Method })
			s.Texts = unrepeated(s.Texts, func(l linkMethod) string { return l.Method })
			s.PgErrors = s.Create != nil || s.Update != nil || s.Delete != nil && len(s.Delete.Blockers) > 0 ||
				slices.ContainsFunc(s.Setters, func(l linkMethod) bool { return len(l.Rules) > 0 })
			list = append(list, s)
		}
	}
	return list, reactions
}

// broken lists the rules that changing one link of e can break.
func broken(m *model.Model, e *model.Entity, link string) []blocker {
	var out []blocker
	for _, r := range e.Rules {
		if r.Link.Name == link || r.Shared.Name == link {
			out = append(out, blocker{ruleConstraint(e, r), r.Message})
		}
	}
	for _, other := range m.Entities {
		for _, r := range other.Rules {
			if r.Link.Target == e.Name && r.Theirs.Name == link {
				out = append(out, blocker{ruleConstraint(other, r), fmt.Sprintf("this %s still has %s that need this %s",
					words(e.Name), words(other.Plural), words(r.Theirs.Target))})
			}
		}
	}
	return out
}

// grantCheck writes one update check as code that sets "passed".
func grantCheck(c check, from *model.Check, current string, first bool) condition {
	out := condition{Lookups: c.Lookups, First: first}
	kind := "domain.Conflict"
	read := func(name, who string) string {
		return fmt.Sprintf("%s, err := s.%s.%s(ctx, %s)\nif err != nil {\nreturn record, err\n}\n",
			name, c.Dep, c.Method, who)
	}
	switch r := from.Record; {
	case r == nil:
		out.Setup = read("linked", current) + "passed := linked " + map[bool]string{true: "==", false: "!="}[from.Absent] + " nil"
	default:
		field := "record." + exported(r.Name+"-id")
		value, set := field, ""
		if r.Optional {
			value, set = "*"+field, field+" != nil && "
		}
		if from.Self {
			// Failing a check about yourself means you are not allowed.
			kind = "domain.Forbidden"
			out.Setup = "passed := " + set + value + " == " + current
		} else {
			out.Setup = read("mine", current) + "passed := mine != nil && " + set + "*mine == " + value
		}
	}
	out.Error = kind + "(" + c.Message + ")"
	return out
}

func unrepeated[T any](methods []T, name func(T) string) []T {
	slices.SortFunc(methods, func(a, b T) int { return cmp.Compare(name(a), name(b)) })
	return slices.CompactFunc(methods, func(a, b T) bool { return name(a) == name(b) })
}

func newInput(f parser.Field) input {
	in := input{Name: exported(f.Name), JSON: lower(f.Name), Kind: f.Type, Optional: f.Optional, Values: f.Values}
	if f.AtLeast != nil {
		in.AtLeast = *f.AtLeast
	}
	if f.AtMost != nil {
		in.AtMost = *f.AtMost
	}
	if f.Default != nil {
		in.Default = fmt.Sprintf("%q", *f.Default)
		if f.Type == "datetime" {
			in.Default = "time.Now()"
			if f.Ahead > 0 {
				in.Default += fmt.Sprintf(".Add(%d * time.Minute)", int(f.Ahead/time.Minute))
			}
		}
	}
	if f.Type == "secret" {
		in.Default = "domain.NewSecret()"
	}
	return in
}

// shown leaves out secrets, which are stored and never read back.
func shown(fields []parser.Field) []parser.Field {
	return slices.DeleteFunc(slices.Clone(fields), func(f parser.Field) bool { return f.Type == "secret" })
}

func hasSecret(m *model.Model) bool {
	return slices.ContainsFunc(m.Entities, func(e *model.Entity) bool { return len(shown(e.Fields)) < len(e.Fields) })
}

// app adds the layers that serve the create scenarios.
func app(m *model.Model, module string, files map[string][]byte) error {
	data := appData{Module: module}
	data.Stores, data.Reactions = collect(m)
	for _, s := range data.Stores {
		if s.SignIn != nil {
			data.SignIn = s.SignIn
		}
		if s.Tx {
			data.Tx = true
		}
	}

	for _, one := range m.Singles {
		data.Singles = append(data.Singles, singleOf(m, module, one))
	}
	for _, one := range m.Rosters {
		data.Rosters = append(data.Rosters, rosterOf(m, module, one))
	}
	for _, k := range m.Keeps {
		data.Keeps = append(data.Keeps, keepData{keepName(k), k.Message})
	}
	_, refusals := guards(m)
	data.Keeps = append(data.Keeps, refusals...)
	for _, e := range m.Enrolments {
		data.Enrolments = append(data.Enrolments, enrolOf(m, module, e))
		data.Tx = true
	}
	for _, p := range m.Pairings {
		data.Pairings = append(data.Pairings, pairData(m, module, p))
		data.Tx = true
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
		"internal/dac/vof_tx_gen.go":      "dac-tx",
		"internal/dal/vof_tx_gen.go":      "dal-tx",
		"cmd/app/main_gen.go":             "main",
		"internal/server/server_gen.go":   "server",
	}
	if data.SignIn != nil {
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			shared["internal/"+layer+"/vof_auth_gen.go"] = layer + "-auth"
		}
	}
	if len(data.Reactions) > 0 {
		data.Tx = true
		shared["internal/dac/vof_outbox_gen.go"] = "dac-outbox"
		shared["internal/dal/vof_outbox_gen.go"] = "dal-outbox"
		shared["internal/service/vof_event_gen.go"] = "service-events"
		shared["internal/worker/vof_worker_gen.go"] = "worker"
	}
	if len(m.Lists)+len(m.Rosters) > 0 {
		data.Lists = true
		shared["internal/domain/vof_page_gen.go"] = "page"
	}
	if data.History = hasHistory(m); data.History {
		shared["internal/domain/vof_actor_gen.go"] = "actor"
	}
	shared["internal/dal/vof_connect_gen.go"] = "dal-connect"
	if hasSecret(m) {
		shared["internal/domain/vof_secret_gen.go"] = "secret"
	}
	for _, r := range data.Reactions {
		value := struct {
			*reaction
			Module string
		}{r, module}
		// The dot keeps these apart from any entity's file.
		if err := render("internal/domain/"+r.File+".event_gen.go", "event", value); err != nil {
			return err
		}
		if err := render("internal/service/"+r.File+".when_gen.go", "reaction", value); err != nil {
			return err
		}
	}

	if slices.ContainsFunc(m.Entities, func(e *model.Entity) bool {
		return slices.ContainsFunc(e.Fields, func(f parser.Field) bool { return f.Type == "decimal" })
	}) {
		shared["internal/handler/vof_decimal_gen.go"] = "handler-decimal"
		shared["internal/service/vof_decimal_gen.go"] = "service-decimal"
	}

	for _, p := range data.Pairings {
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			if err := render("internal/"+layer+"/"+p.File+".pair_gen.go", "pair-"+layer, p); err != nil {
				return err
			}
		}
	}
	for _, one := range data.Enrolments {
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			if err := render("internal/"+layer+"/"+one.File+".enrol_gen.go", "enrol-"+layer, one); err != nil {
				return err
			}
		}
	}
	for _, one := range data.Singles {
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			if err := render("internal/"+layer+"/"+one.File+".one_gen.go", "one-"+layer, one); err != nil {
				return err
			}
		}
	}
	for _, one := range data.Rosters {
		for _, layer := range []string{"domain", "dac", "dal", "service", "handler"} {
			if err := render("internal/"+layer+"/"+one.File+".members_gen.go", "members-"+layer, one); err != nil {
				return err
			}
		}
	}
	for path, name := range shared {
		if err := render(path, name, data); err != nil {
			return err
		}
	}
	for _, s := range data.Stores {
		has := func(inputs []input, kinds ...string) bool {
			return slices.ContainsFunc(inputs, func(i input) bool { return slices.Contains(kinds, i.Kind) })
		}
		value := struct {
			*store
			Module               string
			InputTimes, OutDates bool // whether "time" is imported
		}{s, module,
			s.Create != nil && (has(s.Create.Inputs, "date", "datetime", "time") ||
				slices.ContainsFunc(s.Create.Defaults, func(a assign) bool { return a.Kind == "datetime" })),
			s.Create != nil && (has(s.Create.Inputs, "date", "datetime") || has(s.Create.Outputs, "date", "datetime"))}

		if s.Update != nil {
			for _, layer := range []string{"service", "handler"} {
				path := "internal/" + layer + "/" + s.File + ".update_gen.go"
				if err := render(path, layer+"-update", value); err != nil {
					return err
				}
				// One small type that every update in the layer shares.
				if err := render("internal/"+layer+"/vof_change_gen.go", layer+"-change", value); err != nil {
					return err
				}
			}
		}
		if s.List != nil {
			for _, layer := range []string{"dal", "service", "handler"} {
				path := "internal/" + layer + "/" + s.File + ".get_gen.go"
				if err := render(path, layer+"-list", value); err != nil {
					return err
				}
			}
		}
		if s.Delete != nil {
			for _, layer := range []string{"service", "handler"} {
				// The dot keeps this apart from any entity's file.
				path := "internal/" + layer + "/" + s.File + ".delete_gen.go"
				if err := render(path, layer+"-delete", value); err != nil {
					return err
				}
			}
		}
		for _, layer := range []string{"dac", "dal", "service", "handler"} {
			if s.Create == nil && (layer == "handler" || layer == "service" && s.Delete == nil && s.Update == nil && s.List == nil) {
				continue
			}
			if err := render("internal/"+layer+"/"+s.File+"_gen.go", layer, value); err != nil {
				return err
			}
		}
	}
	return nil
}

var templates = template.Must(template.New("app").Parse(source + outboxSource + listSource + historySource + mainSource + replaceTildes(decimalTemplates) + memberSource + pairSource + singleSource + rosterSource + enrolSource))

// Go raw strings cannot hold a backquote, so templates use "~".
func replaceTildes(s string) string { return strings.ReplaceAll(s, "~", "`") }

// called writes each option's call. Nobody-checks take no caller.
func called(options []option, group, current string) {
	for i, o := range options {
		who := current + ", "
		if o.Not {
			who = ""
		}
		options[i].Call = fmt.Sprintf("s.%s.%s(ctx, %s, %s%q)", o.Dep, o.Holds, group, who, o.Value)
	}
}

// valueQuestion asks about a value on the caller, or those beside them.
func valueQuestion(holder *store, h model.Hold) (method, query string) {
	column := ident(h.Field.Name)
	if h.Among == nil {
		return "Has" + exported(h.Field.Name), fmt.Sprintf(
			"SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1 AND %s::text = $2)", holder.Table, column)
	}
	link := snake(h.Among.Name) + "_id"
	return "Any" + exported(h.Among.Name) + "Has" + exported(h.Field.Name), fmt.Sprintf(
		"SELECT EXISTS (SELECT 1 FROM %s WHERE %s = (SELECT %s FROM %s WHERE id = $1) AND %s::text = $2)",
		holder.Table, link, link, holder.Table, column)
}
