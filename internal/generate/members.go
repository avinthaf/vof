package generate

import (
	"fmt"
	"strconv"

	"vof/internal/model"
)

// member is one question to a many-to-many table: is this pair there?
type member struct {
	Method, Query string
	Anyone        bool // asks about every member, not one
}

// join pairs a new record with the signed-in one.
type join struct {
	Method, Query string
	Args          []string // Go literals for the stated values
}

// pairTable names the table between two entities, and its two columns.
func pairTable(m *model.Model, link model.ManyToMany) (table string, a, b *model.Entity) {
	for _, e := range m.Entities {
		if e.Name == link.A {
			a = e
		}
		if e.Name == link.B {
			b = e
		}
	}
	return snake(a.Plural) + "_" + snake(b.Plural), a, b
}

// holds adds the query behind "has <field> in" to the group's store.
// An empty value accepts any.
func holds(m *model.Model, s *model.Membership, group *store) string {
	other := s.Other()
	method := exported(other) + "Has" + exported(s.Field)
	table, _, _ := pairTable(m, s.Pair)
	column := ident(s.Field)
	if s.Nobody {
		method = "Any" + method
		group.Members = append(group.Members, member{method, fmt.Sprintf(
			"SELECT EXISTS (SELECT 1 FROM %s WHERE %s_id = $1 AND %s IS NOT NULL AND ($2 = '' OR %s::text = $2))",
			table, snake(s.Group), column, column), true})
		return method
	}
	group.Members = append(group.Members, member{method, fmt.Sprintf(
		"SELECT EXISTS (SELECT 1 FROM %s WHERE %s_id = $1 AND %s_id = $2 AND %s IS NOT NULL AND ($3 = '' OR %s::text = $3))",
		table, snake(s.Group), snake(other), column, column), false})
	return method
}

// joins adds the insert that pairs a new record with the signed-in one.
func joins(m *model.Model, j model.Join, e *model.Entity, owner *store) add {
	other := j.Pair.A
	if other == e.Name {
		other = j.Pair.B
	}
	table, _, _ := pairTable(m, j.Pair)
	columns := snake(e.Name) + "_id, " + snake(other) + "_id"
	values := "$1, $2"
	out := join{Method: "Add" + exported(other)}
	for i, set := range j.With {
		columns += ", " + ident(set.Field)
		values += fmt.Sprintf(", $%d", i+3)
		out.Args = append(out.Args, strconv.Quote(set.Value))
	}
	out.Query = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, columns, values)
	owner.Joins = append(owner.Joins, out)
	return add{Method: out.Method, Dep: "store", NewFirst: true}
}

var memberSource = replaceTildes(`
{{define "member-contracts"}}
{{- range .Members}}
	{{.Method}}(ctx context.Context, id{{if not .Anyone}}, member{{end}} int64, value string) (bool, error)
{{- end}}
{{- range .Joins}}
	{{.Method}}(ctx context.Context, id, member int64) error
{{- end}}
{{- range .Values}}
	{{.Method}}(ctx context.Context, id int64, value string) error
{{- end}}{{end}}

{{define "member-queries"}}
{{- range .Members}}
// {{.Method}} reports whether {{if .Anyone}}any pair{{else}}the pair{{end}} is there. An empty value accepts any.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id{{if not .Anyone}}, member{{end}} int64, value string) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id{{if not .Anyone}}, member{{end}}, value).Scan(&found)
	return found, err
}
{{end}}
{{- range .Joins}}
// {{.Method}} pairs the two records.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id, member int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Query}}~, id, member{{range .Args}}, {{.}}{{end}})
	return err
}
{{end}}
{{- range .Values}}
// {{.Method}} stores the value.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id int64, value string) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Query}}~, id, value)
	return err
}
{{end}}{{end}}
`)
