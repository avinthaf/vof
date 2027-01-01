package generate

import (
	"fmt"
	"strings"

	"vof/internal/model"
)

// list is everything generated for one "get" file.
type list struct {
	Method, Path        string // ReadNotifications, /notifications
	Current             string
	Through             string // Go: the getter for the signed-in record's link
	Dep                 string
	Outputs             []input
	Scan                []string
	First, After        string // the query without and with a cursor
	Default, Max        int
	Named               string // the caller's key for the owner, such as boardId
	Checks              []check
	Cursor, Dates, Time bool
	Filtered            bool   // "check each" needs to know who is asking
	Label               string // the block's "(NAME)"
}

// lists adds the query behind each "get" file.
func lists(m *model.Model, byName map[string]*model.Entity, get func(*model.Entity) *store,
	use func(*model.Entity, *model.Entity) string,
	read func(*model.Entity, model.Reference, bool) string,
	build func(*model.Entity, *model.Check, bool) check) {
	for _, l := range m.Lists {
		e := l.Entity
		out := &list{Method: exported(l.Name), Path: "/" + e.Plural, Current: "current" + exported(m.SignIn.Name+"-id"),
			Default: l.Default, Max: l.Max, Cursor: l.Cursor, Label: l.Label, Filtered: len(l.Filters) > 0}
		if l.Named {
			out.Named = lower(l.Owner.Name + "-id")
			for _, ch := range l.Checks {
				one := build(e, ch, false)
				called(one.Allow, "owner", out.Current)
				out.Checks = append(out.Checks, one)
			}
		}
		if l.Through != nil {
			out.Through = read(m.SignIn, *l.Through, false)
			out.Dep = use(e, m.SignIn)
		}

		columns := []string{"id"}
		add := func(column string, stored input) {
			columns = append(columns, column)
			out.Scan = append(out.Scan, "&record."+stored.Name)
			out.Outputs = append(out.Outputs, stored)
			out.Dates = out.Dates || stored.Kind == "date" || stored.Kind == "datetime"
		}
		for _, f := range shown(e.Fields) {
			add(ident(f.Name), newInput(f))
		}
		for _, r := range e.References {
			add(snake(r.Name)+"_id", input{Name: exported(r.Name + "-id"), JSON: lower(r.Name + "-id"),
				Kind: "number", Optional: r.Optional})
		}

		// The cursor is the last row's sort value and ID. The ID breaks ties.
		key, kind := "id", "bigint"
		if l.OrderBy != nil {
			key, kind = ident(l.OrderBy.Name), sqlTypes[l.OrderBy.Type]
		}
		owner := snake(l.Owner.Name) + "_id"
		direction, past := "ASC", ">"
		if l.Descending {
			direction, past = "DESC", "<"
		}
		selected := fmt.Sprintf("SELECT %s, %s::text AS sort_value FROM %s WHERE %s = $1",
			strings.Join(columns, ", "), key, ident(e.Plural), owner)
		// The database filters, so a page is never left short.
		next := 3
		if out.Filtered {
			for _, f := range l.Filters {
				selected += " AND " + passes(m, f, ident(e.Plural), "$3")
			}
			next = 4
		}
		sorted := fmt.Sprintf(" ORDER BY %s %s, id %s LIMIT $2", key, direction, direction)
		if key == "id" {
			sorted = fmt.Sprintf(" ORDER BY id %s LIMIT $2", direction)
		}
		out.First = selected + sorted
		out.After = fmt.Sprintf("%s AND (%s, id) %s (($%d::text)::%s, $%d)%s", selected, key, past, next, kind, next+1, sorted)

		get(e).List = out
	}
}

// passes is the SQL for one "check each", asked of every row.
func passes(m *model.Model, c *model.Check, table, viewer string) string {
	var any []string
	for _, one := range c.Any() {
		pairs, _, _ := pairTable(m, one.Pair)
		column := "p." + ident(one.Field)
		where := fmt.Sprintf("p.%s_id = %s.id AND %s IS NOT NULL", snake(one.Group), table, column)
		if one.Value != "" {
			where += fmt.Sprintf(" AND %s::text = '%s'", column, strings.ReplaceAll(one.Value, "'", "''"))
		}
		not := ""
		if one.Nobody {
			not = "NOT "
		} else {
			where += fmt.Sprintf(" AND p.%s_id = %s", snake(one.Other()), viewer)
		}
		// "Nobody has it" passes a record when no such pair exists.
		any = append(any, fmt.Sprintf("%sEXISTS (SELECT 1 FROM %s p WHERE %s)", not, pairs, where))
	}
	return "(" + strings.Join(any, " OR ") + ")"
}
