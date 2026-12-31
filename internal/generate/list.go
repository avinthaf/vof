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
}

// lists adds the query behind each "get" file.
func lists(m *model.Model, byName map[string]*model.Entity, get func(*model.Entity) *store,
	use func(*model.Entity, *model.Entity) string,
	read func(*model.Entity, model.Reference, bool) string,
	build func(*model.Entity, *model.Check, bool) check) {
	for _, l := range m.Lists {
		e := l.Entity
		out := &list{Method: exported(l.Name), Path: "/" + e.Plural, Current: "current" + exported(m.SignIn.Name+"-id"),
			Default: l.Default, Max: l.Max, Cursor: l.Cursor}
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
		for _, f := range e.Fields {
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
		sorted := fmt.Sprintf(" ORDER BY %s %s, id %s LIMIT $2", key, direction, direction)
		if key == "id" {
			sorted = fmt.Sprintf(" ORDER BY id %s LIMIT $2", direction)
		}
		out.First = selected + sorted
		out.After = fmt.Sprintf("%s AND (%s, id) %s (($3::text)::%s, $4)%s", selected, key, past, kind, sorted)

		get(e).List = out
	}
}
