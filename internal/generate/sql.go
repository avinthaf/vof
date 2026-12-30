package generate

import (
	"fmt"
	"slices"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

var sqlTypes = map[string]string{
	"text": "text", "email": "text", "number": "bigint",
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

type column struct {
	name, definition, comment string
}

// table writes one CREATE TABLE, with the column types lined up.
func table(name string, columns []column, extra ...string) string {
	width := 0
	for _, c := range columns {
		width = max(width, len(c.name))
	}
	var lines []string
	for _, c := range columns {
		line := fmt.Sprintf("    %-*s %s", width, c.name, c.definition)
		if c.comment != "" {
			line = "    -- " + c.comment + "\n" + line
		}
		lines = append(lines, line)
	}
	for _, e := range extra {
		lines = append(lines, "    "+e)
	}
	return fmt.Sprintf("CREATE TABLE %s (\n%s\n);\n", name, strings.Join(lines, ",\n"))
}

// ordered puts each table after the tables it points to.
// Links that form a loop are returned so they can be added afterwards.
func ordered(entities []*model.Entity) (sorted []*model.Entity, late map[string]bool) {
	done := map[string]bool{}
	late = map[string]bool{}
	ready := func(e *model.Entity) bool {
		for _, r := range e.References {
			if !done[r.Target] && !late[e.Name+" "+r.Target] {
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

func migration(m *model.Model) string {
	byName := map[string]*model.Entity{}
	for _, e := range m.Entities {
		byName[e.Name] = e
	}
	sorted, late := ordered(m.Entities)

	var tables, drops, unlinks []string
	var indexes, constraints strings.Builder
	for _, e := range sorted {
		name := ident(e.Plural)
		columns := []column{{"id", "bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY", ""}}

		for _, f := range e.Fields {
			col := ident(f.Name)
			columns = append(columns, column{col, fieldColumn(f), ""})

			if f.Unique {
				value := col
				if f.Type == "email" {
					value = "lower(" + col + ")"
				}
				fmt.Fprintf(&indexes, "CREATE UNIQUE INDEX %s_%s_key ON %s (%s);\n",
					snake(e.Plural), snake(f.Name), name, value)
			}
		}

		if e.SignIn != "" {
			columns = append(columns, column{"password_hash", "text NOT NULL", ""})
		}

		for _, r := range e.References {
			target := byName[r.Target]
			col := snake(r.Name) + "_id"
			link := fmt.Sprintf("REFERENCES %s (id) ON DELETE %s", ident(target.Plural), onDelete[r.OnDelete])

			def, comment := "bigint", ""
			if !r.Optional {
				def += " NOT NULL"
			}
			if r.OnDelete == "block" {
				comment = fmt.Sprintf("RESTRICT blocks deleting %s %s that still has %s.",
					article(r.Target), words(r.Target), words(e.Plural))
			}
			if late[e.Name+" "+r.Target] {
				constraint := fmt.Sprintf("%s_%s_fkey", snake(e.Plural), col)
				fmt.Fprintf(&constraints, "ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) %s;\n",
					name, constraint, col, link)
				unlinks = append(unlinks, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;\n", name, constraint))
				comment = ""
			} else {
				def += " " + link
			}
			columns = append(columns, column{col, def, comment})
			fmt.Fprintf(&indexes, "CREATE INDEX %s_%s_idx ON %s (%s);\n", snake(e.Plural), col, name, col)
		}
		tables = append(tables, table(name, columns))
		drops = append(drops, "DROP TABLE "+name+";\n")
	}

	for _, link := range m.ManyToMany {
		a, b := byName[link.A], byName[link.B]
		name := snake(a.Plural) + "_" + snake(b.Plural)
		var columns []column
		for _, e := range []*model.Entity{a, b} {
			columns = append(columns, column{snake(e.Name) + "_id",
				fmt.Sprintf("bigint NOT NULL REFERENCES %s (id) ON DELETE CASCADE", ident(e.Plural)), ""})
		}
		for _, f := range link.Fields {
			columns = append(columns, column{ident(f.Name), fieldColumn(f), ""})
		}
		tables = append(tables, table(name, columns,
			fmt.Sprintf("PRIMARY KEY (%s, %s)", columns[0].name, columns[1].name)))
		fmt.Fprintf(&indexes, "CREATE INDEX %s_%s_idx ON %s (%s);\n",
			name, columns[1].name, name, columns[1].name)
		drops = append(drops, "DROP TABLE "+name+";\n")
	}

	if e := m.SignIn; e != nil {
		col := snake(e.Name) + "_id"
		tables = append(tables, table("vof_sessions", []column{
			{"token_hash", "bytea PRIMARY KEY", ""},
			{col, fmt.Sprintf("bigint NOT NULL REFERENCES %s (id) ON DELETE CASCADE", ident(e.Plural)), ""},
			{"expires_at", "timestamptz NOT NULL", ""},
		}))
		fmt.Fprintf(&indexes, "CREATE INDEX vof_sessions_%s_idx ON vof_sessions (%s);\n", col, col)
		drops = append(drops, "DROP TABLE vof_sessions;\n")
	}

	if len(m.Reactions) > 0 {
		tables = append(tables, table("vof_outbox", []column{
			{"id", "bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY", ""},
			{"handler", "text NOT NULL", ""},
			{"payload", "jsonb NOT NULL", ""},
			{"created_at", "timestamptz NOT NULL DEFAULT now()", ""},
			{"attempts", "integer NOT NULL DEFAULT 0", ""},
			{"next_try_at", "timestamptz NOT NULL DEFAULT now()", ""},
			{"done_at", "timestamptz", ""},
			{"failed_at", "timestamptz", ""},
			{"last_error", "text", ""},
		}))
		indexes.WriteString("CREATE INDEX vof_outbox_ready_idx ON vof_outbox (id)\n    WHERE done_at IS NULL AND failed_at IS NULL;\n")
		drops = append(drops, "DROP TABLE vof_outbox;\n")
	}

	// History has no foreign keys, so it outlives what it describes.
	for _, e := range sorted {
		if !e.Logs() {
			continue
		}
		name, id := snake(e.Name)+"_logs", snake(e.Name)+"_id"
		tables = append(tables, table(name, []column{
			{"id", "bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY", ""},
			{id, "bigint NOT NULL", ""},
			{"actor_id", "bigint NOT NULL", ""},
			{"actor_name", "text NOT NULL", ""},
			{"record_name", "text NOT NULL", ""},
			{"action", "text NOT NULL", ""},
			{"field", "text", ""},
			{"from_value", "text", ""},
			{"from_name", "text", ""},
			{"to_value", "text", ""},
			{"to_name", "text", ""},
			{"created_at", "timestamptz NOT NULL DEFAULT now()", ""},
		}))
		fmt.Fprintf(&indexes, "CREATE INDEX %s_%s_idx ON %s (%s, id);\n", name, id, name, id)
		drops = append(drops, "DROP TABLE "+name+";\n")
	}

	for _, l := range m.Lists {
		if l.OrderBy != nil {
			owner := snake(l.Owner.Name) + "_id"
			fmt.Fprintf(&indexes, "CREATE INDEX %s ON %s (%s, %s, id);\n",
				limited(fmt.Sprintf("%s_%s_%s_idx", snake(l.Entity.Plural), owner, snake(l.OrderBy.Name))),
				ident(l.Entity.Plural), owner, ident(l.OrderBy.Name))
		}
	}

	up := "-- +goose Up\n" + strings.Join(tables, "\n")
	for _, block := range []string{constraints.String(), indexes.String()} {
		if block != "" {
			up += "\n" + block
		}
	}
	// A rule is a two-column foreign key, so the database keeps it true.
	// An empty column skips the check.
	keys := map[string]bool{}
	var rules strings.Builder
	for _, e := range sorted {
		for _, r := range e.Rules {
			name := ruleConstraint(e, r)
			if r.Member != nil {
				// The pair table proves membership. A wanted value is checked in Go.
				if r.Member.Value == "" {
					table, _, _ := pairTable(m, r.Member.Pair)
					fmt.Fprintf(&rules, "-- %s ENTITY %s\nALTER TABLE %s ADD CONSTRAINT %s\n    FOREIGN KEY (%s_id, %s_id) REFERENCES %s (%s_id, %s_id);\n",
						strings.ToUpper(e.Name), r.Name, ident(e.Plural), name,
						snake(r.Shared.Name), snake(r.Link.Name), table, snake(r.Member.Group), snake(r.Member.Other()))
					unlinks = append(unlinks, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;\n", ident(e.Plural), name))
				}
				continue
			}
			target := byName[r.Link.Target]
			shared, theirs := snake(r.Shared.Name)+"_id", snake(r.Theirs.Name)+"_id"
			key := limited(fmt.Sprintf("%s_id_%s_key", snake(target.Plural), theirs))
			if !keys[key] {
				keys[key] = true
				fmt.Fprintf(&rules, "ALTER TABLE %s ADD CONSTRAINT %s UNIQUE (id, %s);\n",
					ident(target.Plural), key, theirs)
			}
			fmt.Fprintf(&rules, "-- %s ENTITY %s\nALTER TABLE %s ADD CONSTRAINT %s\n    FOREIGN KEY (%s_id, %s) REFERENCES %s (id, %s);\n",
				strings.ToUpper(e.Name), r.Name, ident(e.Plural), name,
				snake(r.Link.Name), shared, ident(target.Plural), theirs)
			unlinks = append(unlinks, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;\n", ident(e.Plural), name))
		}
	}
	if rules.Len() > 0 {
		up += "\n" + rules.String()
	}

	slices.Reverse(drops)
	return up + "\n-- +goose Down\n" + strings.Join(unlinks, "") + strings.Join(drops, "")
}

// fieldColumn is the column definition of one field.
func fieldColumn(f parser.Field) string {
	col := ident(f.Name)
	def := sqlTypes[f.Type]
	if f.AtMost != nil {
		def = fmt.Sprintf("varchar(%d)", *f.AtMost)
	}
	if !f.Optional {
		def += " NOT NULL"
	}
	if f.Default != nil {
		value := quoteSQL(*f.Default)
		if f.Type == "datetime" {
			value = "now()"
		}
		def += " DEFAULT " + value
	}
	if f.Type == "enums" {
		var values []string
		for _, v := range f.Values {
			values = append(values, quoteSQL(v))
		}
		def += fmt.Sprintf(" CHECK (%s IN (%s))", col, strings.Join(values, ", "))
	}
	if f.AtLeast != nil {
		def += fmt.Sprintf(" CHECK (char_length(%s) >= %d)", col, *f.AtLeast)
	}
	return def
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
