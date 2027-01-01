package generate

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"vof/internal/model"
	"vof/internal/parser"
)

var sqlTypes = map[string]string{
	"secret": "text", "text": "text", "email": "text", "number": "bigint",
	"date": "date", "datetime": "timestamptz", "yes-no": "boolean", "decimal": "numeric",
	"enums": "text", "time": "interval",
}

// PostgreSQL words that must be quoted when used as a name.
var reservedSQL = strings.Fields(`all analyse analyze and any array as asc asymmetric
	authorization between binary both case cast check collate column constraint create
	cross current_date current_role current_time current_timestamp current_user default
	deferrable desc distinct do else end except false fetch for foreign freeze from full
	grant group having ilike in initially inner intersect into is isnull join lateral
	leading left like limit localtime localtimestamp natural not notnull null offset on
	only or order outer overlaps placing primary references returning right select
	session_user similar some symmetric table tablesample then to trailing true union
	unique user using variadic verbose when where window with`)

var onDelete = map[string]string{"block": "RESTRICT", "unlink": "SET NULL", "delete": "CASCADE"}

func ident(name string) string {
	s := snake(name)
	if slices.Contains(reservedSQL, s) {
		return `"` + s + `"`
	}
	return s
}

// ordered puts each table after the tables it points to.
// Links that form a loop are returned so they can be added afterwards.
func ordered(entities []*model.Entity) (sorted []*model.Entity, late map[string]bool) {
	done := map[string]bool{}
	late = map[string]bool{}
	ready := func(e *model.Entity) bool {
		for _, r := range e.References {
			if r.Target != e.Name && !done[r.Target] && !late[e.Name+" "+r.Target] {
				return false
			}
		}
		return true
	}
	for len(sorted) < len(entities) {
		i := slices.IndexFunc(entities, func(e *model.Entity) bool { return !done[e.Name] && ready(e) })
		if i >= 0 {
			sorted = append(sorted, entities[i])
			done[entities[i].Name] = true
			continue
		}
		// Every remaining table waits on another, so postpone one link in a loop.
		for _, e := range entities {
			j := slices.IndexFunc(e.References, func(r model.Reference) bool {
				return !done[r.Target] && !late[e.Name+" "+r.Target] &&
					reaches(entities, r.Target, e.Name, map[string]bool{})
			})
			if !done[e.Name] && j >= 0 {
				late[e.Name+" "+e.References[j].Target] = true
				break
			}
		}
	}
	return sorted, late
}

// reaches reports whether "from" points to "to", directly or through others.
func reaches(entities []*model.Entity, from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	i := slices.IndexFunc(entities, func(e *model.Entity) bool { return e.Name == from })
	return slices.ContainsFunc(entities[i].References, func(r model.Reference) bool {
		return reaches(entities, r.Target, to, seen)
	})
}

// SchemaOf describes the database the model needs.
func SchemaOf(m *model.Model) *Schema {
	byName := map[string]*model.Entity{}
	for _, e := range m.Entities {
		byName[e.Name] = e
	}
	sorted, late := ordered(m.Entities)
	s := &Schema{}

	id := func(label string) Column {
		return Column{Name: "id", Label: label, Type: "bigint", Key: "GENERATED ALWAYS AS IDENTITY PRIMARY KEY"}
	}
	column := func(name, label, typ string) Column { return Column{Name: name, Label: label, Type: typ} }
	required := func(name, label, typ string) Column {
		return Column{Name: name, Label: label, Type: typ, NotNull: true}
	}
	now := func(name, label string) Column {
		return Column{Name: name, Label: label, Type: "timestamptz", NotNull: true, Default: "now()"}
	}
	table := func(name, label string, columns ...Column) {
		s.Tables = append(s.Tables, Table{Name: name, Label: label, Columns: columns})
	}
	index := func(table, name, what string, columns ...string) {
		s.Indexes = append(s.Indexes, Index{Table: table, Name: name, Columns: columns,
			SQL: fmt.Sprintf("CREATE INDEX %s ON %s %s;\n", name, table, what)})
	}
	cascade := func(e *model.Entity) string {
		return fmt.Sprintf("REFERENCES %s (id) ON DELETE CASCADE", ident(e.Plural))
	}

	for _, e := range sorted {
		name, label := ident(e.Plural), "entity."+e.Name
		columns := []Column{id(label)}

		for _, f := range e.Fields {
			c := fieldColumn(f, label)
			columns = append(columns, c)

			if f.Unique {
				value := c.Name
				if f.Type == "email" {
					value = "lower(" + c.Name + ")"
				}
				key := snake(e.Plural) + "_" + snake(f.Name) + "_key"
				s.Indexes = append(s.Indexes, Index{Table: name, Name: key, Unique: true, Columns: []string{c.Name},
					SQL: fmt.Sprintf("CREATE UNIQUE INDEX %s ON %s (%s);\n", key, name, value)})
			}
		}

		if e.SignIn != "" {
			columns = append(columns, required("password_hash", label+".password", "text"))
		}

		for _, r := range e.References {
			target := byName[r.Target]
			c := column(snake(r.Name)+"_id", label+"."+r.Name, "bigint")
			c.NotNull = !r.Optional
			c.References = fmt.Sprintf("REFERENCES %s (id) ON DELETE %s", ident(target.Plural), onDelete[r.OnDelete])
			c.Late = late[e.Name+" "+r.Target]
			if r.OnDelete == "block" {
				c.comment = fmt.Sprintf("RESTRICT blocks deleting %s %s that still has %s.",
					article(r.Target), words(r.Target), words(e.Plural))
			}
			columns = append(columns, c)
			index(name, snake(e.Plural)+"_"+c.Name+"_idx", "("+c.Name+")", c.Name)
		}
		table(name, label, columns...)
	}

	for _, link := range m.ManyToMany {
		a, b := byName[link.A], byName[link.B]
		name := snake(a.Plural) + "_" + snake(b.Plural)
		label := "entity." + a.Name + " and entity." + b.Name
		var columns []Column
		for _, e := range []*model.Entity{a, b} {
			c := required(snake(e.Name)+"_id", label+" "+e.Name, "bigint")
			c.References = cascade(e)
			columns = append(columns, c)
		}
		for _, f := range link.Fields {
			columns = append(columns, fieldColumn(f, label))
		}
		table(name, label, columns...)
		s.Tables[len(s.Tables)-1].Primary = columns[0].Name + ", " + columns[1].Name
		index(name, name+"_"+columns[1].Name+"_idx", "("+columns[1].Name+")", columns[1].Name)
	}

	// Links from a kind to itself. The second column says "other".
	for _, link := range m.Selves {
		e := byName[link.A]
		name, one, other := selfTable(e)
		label := "entity." + e.Name + " and entity." + e.Name
		var columns []Column
		for _, side := range []string{one, other} {
			c := required(side, label+" "+e.Name, "bigint")
			c.References = cascade(e)
			columns = append(columns, c)
		}
		for _, f := range link.Fields {
			columns = append(columns, fieldColumn(f, label))
		}
		table(name, label, columns...)
		s.Tables[len(s.Tables)-1].Primary = one + ", " + other
		index(name, name+"_"+other+"_idx", "("+other+")", other)
	}

	if e := m.SignIn; e != nil {
		col := snake(e.Name) + "_id"
		who := required(col, "sign-in", "bigint")
		who.References = cascade(e)
		table("vof_sessions", "sign-in",
			Column{Name: "token_hash", Label: "sign-in", Type: "bytea", Key: "PRIMARY KEY"},
			who, required("expires_at", "sign-in", "timestamptz"))
		index("vof_sessions", "vof_sessions_"+col+"_idx", "("+col+")", col)
	}

	if len(m.Reactions) > 0 {
		const l = "when files"
		attempts := required("attempts", l, "integer")
		attempts.Default = "0"
		table("vof_outbox", l, id(l),
			required("handler", l, "text"), required("payload", l, "jsonb"), now("created_at", l),
			attempts, now("next_try_at", l),
			column("done_at", l, "timestamptz"), column("failed_at", l, "timestamptz"), column("last_error", l, "text"))
		s.Indexes = append(s.Indexes, Index{Table: "vof_outbox", Name: "vof_outbox_ready_idx", Columns: []string{"id"},
			SQL: "CREATE INDEX vof_outbox_ready_idx ON vof_outbox (id)\n    WHERE done_at IS NULL AND failed_at IS NULL;\n"})
	}

	// History has no foreign keys, so it outlives what it describes.
	for _, e := range sorted {
		if !e.Logs() {
			continue
		}
		name, key, l := snake(e.Name)+"_logs", snake(e.Name)+"_id", "entity."+e.Name+" history"
		table(name, l, id(l),
			required(key, l, "bigint"), column("actor_id", l, "bigint"), required("actor_name", l, "text"),
			required("record_name", l, "text"), required("action", l, "text"), column("field", l, "text"),
			column("from_value", l, "text"), column("from_name", l, "text"),
			column("to_value", l, "text"), column("to_name", l, "text"), now("created_at", l))
		index(name, name+"_"+key+"_idx", "("+key+", id)", key, "id")
	}

	for _, l := range m.Lists {
		if l.OrderBy != nil {
			owner, by := snake(l.Owner.Name)+"_id", ident(l.OrderBy.Name)
			index(ident(l.Entity.Plural),
				limited(fmt.Sprintf("%s_%s_%s_idx", snake(l.Entity.Plural), owner, snake(l.OrderBy.Name))),
				fmt.Sprintf("(%s, %s, id)", owner, by), owner, by)
		}
	}

	// A rule is a two-column foreign key, so the database keeps it true.
	// An empty column skips the check.
	keys := map[string]bool{}
	for _, e := range sorted {
		for _, r := range e.Rules {
			rule := Constraint{Table: ident(e.Plural), Name: ruleConstraint(e, r),
				Note: strings.ToUpper(e.Name) + " ENTITY " + r.Name}
			if r.Member != nil {
				// The pair table proves membership. A wanted value is checked in Go.
				if r.Member.Value == "" {
					pairs, _, _ := pairTable(m, r.Member.Pair)
					rule.Columns = []string{snake(r.Shared.Name) + "_id", snake(r.Link.Name) + "_id"}
					rule.Definition = fmt.Sprintf("FOREIGN KEY (%s) REFERENCES %s (%s_id, %s_id)",
						strings.Join(rule.Columns, ", "), pairs, snake(r.Member.Group), snake(r.Member.Other()))
					s.Rules = append(s.Rules, rule)
				}
				continue
			}
			target := byName[r.Link.Target]
			shared, theirs := snake(r.Shared.Name)+"_id", snake(r.Theirs.Name)+"_id"
			key := limited(fmt.Sprintf("%s_id_%s_key", snake(target.Plural), theirs))
			if !keys[key] {
				keys[key] = true
				s.Rules = append(s.Rules, Constraint{Table: ident(target.Plural), Name: key,
					Definition: fmt.Sprintf("UNIQUE (id, %s)", theirs), Columns: []string{"id", theirs}})
			}
			rule.Columns = []string{snake(r.Link.Name) + "_id", shared}
			rule.Definition = fmt.Sprintf("FOREIGN KEY (%s) REFERENCES %s (id, %s)",
				strings.Join(rule.Columns, ", "), ident(target.Plural), theirs)
			s.Rules = append(s.Rules, rule)
		}
	}
	s.Triggers = append(histories(m), triggers(m)...)
	refusing, _ := guards(m)
	s.Triggers = append(s.Triggers, refusing...)
	return s
}

// interval writes a length of time in hours, which no clock change alters.
func interval(d time.Duration) string {
	return fmt.Sprintf("interval '%d minutes'", int(d/time.Minute))
}

// fieldColumn describes the column of one field.
func fieldColumn(f parser.Field, owner string) Column {
	c := Column{Name: ident(f.Name), Label: owner + "." + f.Name, Type: sqlTypes[f.Type], NotNull: !f.Optional}
	if f.AtMost != nil {
		c.Type = fmt.Sprintf("varchar(%d)", *f.AtMost)
	}
	if f.Default != nil {
		c.Default = quoteSQL(*f.Default)
		if f.Type == "datetime" {
			c.Default = "now()"
			if f.Ahead > 0 {
				c.Default += " + " + interval(f.Ahead)
			}
		}
	}
	if f.Type == "enums" {
		for _, v := range f.Values {
			c.Values = append(c.Values, quoteSQL(v))
		}
	}
	if f.AtLeast != nil {
		c.Min = *f.AtLeast
	}
	return c
}

// ruleConstraint names the foreign key that keeps a rule.
func ruleConstraint(e *model.Entity, r model.Rule) string {
	return limited(fmt.Sprintf("%s_%s_%s_rule", snake(e.Plural), snake(r.Link.Name), snake(r.Shared.Name)))
}

// limited cuts a name to the length PostgreSQL keeps.
func limited(name string) string {
	return name[:min(len(name), 63)]
}

// quoteSQL writes a text value inside SQL.
func quoteSQL(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func words(name string) string {
	return strings.ReplaceAll(name, "-", " ")
}

// article picks "a" or "an". Words like "user" start with a "you" sound.
func article(word string) string {
	youSound := strings.HasPrefix(word, "us") || strings.HasPrefix(word, "uni")
	if !youSound && strings.ContainsRune("aeiou", rune(word[0])) {
		return "an"
	}
	return "a"
}
