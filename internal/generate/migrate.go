package generate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// SnapshotFile records the schema the migrations build.
const SnapshotFile = "vof.snapshot.json"

// Snapshot writes a schema down.
func Snapshot(s *Schema) []byte {
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		panic(err) // a schema is only strings, numbers and lists
	}
	return append(out, '\n')
}

// ReadSnapshot reads what Snapshot wrote.
func ReadSnapshot(data []byte) (*Schema, error) {
	s := &Schema{}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("%s: %w", SnapshotFile, err)
	}
	return s, nil
}

// A Risk is a change that voc will not write.
type Risk struct {
	What    string   // the change, in the words of the .vf files
	Why     string   // what can go wrong
	Instead []string // what you can do
	Draft   string   // the line for the changes file, if there is one
}

func (r Risk) String() string {
	out := r.What + "\n  " + r.Why
	for _, line := range r.Instead {
		out += "\n  " + line
	}
	return out
}

// Migration is the SQL that turns the old schema into the new one.
// It is empty when nothing changed, or when there are risks.
func Migration(old, new *Schema, answers []Answer) (string, []Risk, error) {
	old = old.clone()
	var up, down []string
	allowed := map[string]bool{} // what may be removed
	fills := map[string]string{} // the SQL that fills each label
	// Renames come first, so later lines can use the new names.
	for _, a := range answers {
		if a.Verb != "rename" {
			continue
		}
		u, d, err := rename(old, new, a)
		if err != nil {
			return "", nil, err
		}
		up, down = append(up, u...), append(down, d...)
	}
	for _, a := range answers {
		switch a.Verb {
		case "remove":
			t, _ := old.find(a.Target)
			still, _ := new.find(a.Target)
			if t < 0 || still >= 0 {
				return "", nil, fmt.Errorf("%s:%d: %s is not something your .vf files removed", ChangesFile, a.Line, a.Target)
			}
			allowed[a.Target] = true
		case "populate":
			t, c := new.find(a.Target)
			if c < 0 {
				return "", nil, fmt.Errorf("%s:%d: there is no field called %s", ChangesFile, a.Line, a.Target)
			}
			column := new.Tables[t].Columns[c]
			ot, oc := old.find(a.Target)
			if !column.NotNull || oc >= 0 && old.Tables[ot].Columns[oc].NotNull {
				return "", nil, fmt.Errorf("%s:%d: %s has not just become required", ChangesFile, a.Line, a.Target)
			}
			if a.Each != nil {
				sql, err := fillEach(old, new, a)
				if err != nil {
					return "", nil, fmt.Errorf("%s:%d: %w", ChangesFile, a.Line, err)
				}
				fills[a.Target] = sql
				continue
			}
			if a.Value == "" {
				continue // still a question
			}
			if err := fill(column, a); err != nil {
				return "", nil, err
			}
			table := new.Tables[t].Name
			only := ""
			if oc >= 0 {
				only = " WHERE " + column.Name + " IS NULL"
			}
			fills[a.Target] = fmt.Sprintf("UPDATE %s SET %s = %s%s;\n", table, column.Name, quoteSQL(a.Value), only)
		}
	}
	if risks := scan(old, new, allowed, fills); len(risks) > 0 {
		return "", risks, nil
	}

	forward := strings.Join(up, "")
	if more := statements(old, new, fills); more != "" {
		if forward != "" {
			forward += "\n"
		}
		forward += more
	}
	if forward == "" {
		return "", nil, nil
	}
	// A removed column comes back empty, so it cannot be required.
	undo := old.clone()
	for i, t := range undo.Tables {
		for j, c := range t.Columns {
			if allowed[c.Label] {
				undo.Tables[i].Columns[j].NotNull = false
			}
		}
	}
	back := statements(new, undo, nil)
	if len(allowed) > 0 {
		back = "-- Removed data does not come back.\n" + back
	}
	slices.Reverse(down)
	return SQLHeader + "-- +goose Up\n" + forward + "\n-- +goose Down\n" + back + strings.Join(down, ""), nil, nil
}

func find[T any](list []T, name string, of func(T) string) (T, bool) {
	i := slices.IndexFunc(list, func(x T) bool { return of(x) == name })
	if i < 0 {
		var none T
		return none, false
	}
	return list[i], true
}

func (s *Schema) table(name string) (Table, bool) {
	return find(s.Tables, name, func(t Table) string { return t.Name })
}

func (t Table) column(name string) (Column, bool) {
	return find(t.Columns, name, func(c Column) string { return c.Name })
}

func sameIndex(s *Schema, i Index) bool {
	other, ok := find(s.Indexes, i.Name, func(i Index) string { return i.Name })
	return ok && other.SQL == i.SQL
}

func sameRule(s *Schema, r Constraint) bool {
	return slices.ContainsFunc(s.Rules, func(o Constraint) bool {
		return o.Name == r.Name && o.Table == r.Table && o.Definition == r.Definition
	})
}

// statements changes one schema into another, in an order PostgreSQL accepts.
func statements(from, to *Schema, fills map[string]string) string {
	var drops, creates, columns, keys, indexes, rules, triggers strings.Builder
	for _, t := range from.Triggers {
		if !slices.Contains(to.Triggers, t) {
			drops.WriteString(t.drop())
		}
	}
	for _, t := range to.Triggers {
		if !slices.Contains(from.Triggers, t) {
			triggers.WriteString(t.SQL)
		}
	}

	// Rules go first, foreign keys before the unique keys they use.
	for _, r := range slices.Backward(from.Rules) {
		if !sameRule(to, r) {
			drops.WriteString(dropConstraint(r.Table, r.Name))
		}
	}
	for _, i := range from.Indexes {
		if _, kept := to.table(i.Table); kept && !sameIndex(to, i) {
			fmt.Fprintf(&drops, "DROP INDEX %s;\n", i.Name)
		}
	}

	for _, t := range to.Tables {
		old, ok := from.table(t.Name)
		if !ok {
			creates.WriteString(t.create())
			for _, c := range t.Columns {
				if c.Late {
					keys.WriteString(addForeignKey(t.Name, c))
				}
			}
			continue
		}
		for _, c := range t.Columns {
			was, ok := old.column(c.Name)
			if !ok {
				sql, filled := fills[c.Label]
				added := c
				added.NotNull = c.NotNull && !filled
				fmt.Fprintf(&columns, "ALTER TABLE %s ADD COLUMN %s %s;\n", t.Name, c.Name, added.definition())
				if filled {
					columns.WriteString(sql)
					fmt.Fprintf(&columns, "ALTER TABLE %s ALTER COLUMN %s SET NOT NULL;\n", t.Name, c.Name)
				}
				if c.Late {
					keys.WriteString(addForeignKey(t.Name, c))
				}
				continue
			}
			alter(&columns, &keys, t.Name, was, c, fills)
		}
		for _, was := range old.Columns {
			if _, ok := t.column(was.Name); !ok {
				fmt.Fprintf(&columns, "ALTER TABLE %s DROP COLUMN %s;\n", t.Name, was.Name)
			}
		}
	}
	// A dropped table goes after those that point at it.
	for _, t := range slices.Backward(from.Tables) {
		if _, kept := to.table(t.Name); !kept {
			for _, c := range t.Columns {
				if c.Late {
					drops.WriteString(dropConstraint(t.Name, objectName(t.Name, c.Name, "fkey")))
				}
			}
		}
	}
	for _, t := range slices.Backward(from.Tables) {
		if _, kept := to.table(t.Name); !kept {
			fmt.Fprintf(&columns, "DROP TABLE %s;\n", t.Name)
		}
	}

	for _, i := range to.Indexes {
		if !sameIndex(from, i) {
			indexes.WriteString(i.SQL)
		}
	}
	for _, r := range to.Rules {
		if !sameRule(from, r) {
			rules.WriteString(addRule(r))
		}
	}

	var blocks []string
	for _, b := range []*strings.Builder{&drops, &creates, &columns, &keys, &indexes, &rules, &triggers} {
		if b.Len() > 0 {
			blocks = append(blocks, b.String())
		}
	}
	return strings.Join(blocks, "\n")
}

// alter changes one column that both schemas have.
func alter(columns, keys *strings.Builder, table string, was, c Column, fills map[string]string) {
	change := func(format string, args ...any) {
		fmt.Fprintf(columns, "ALTER TABLE %s ALTER COLUMN %s "+format+";\n", append([]any{table, c.Name}, args...)...)
	}
	check := was.check() != c.check()
	if check && was.check() != "" {
		columns.WriteString(dropConstraint(table, objectName(table, c.Name, "check")))
	}
	if was.References != c.References && was.References != "" {
		columns.WriteString(dropConstraint(table, objectName(table, c.Name, "fkey")))
	}
	if was.Type != c.Type {
		change("TYPE %s", c.Type)
	}
	switch {
	case c.Default == was.Default:
	case c.Default == "":
		change("DROP DEFAULT")
	default:
		change("SET DEFAULT %s", c.Default)
	}
	switch {
	case c.NotNull == was.NotNull:
	case c.NotNull:
		columns.WriteString(fills[c.Label])
		change("SET NOT NULL")
	default:
		change("DROP NOT NULL")
	}
	if check && c.check() != "" {
		fmt.Fprintf(columns, "ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);\n",
			table, objectName(table, c.Name, "check"), c.check())
	}
	if was.References != c.References && c.References != "" {
		keys.WriteString(addForeignKey(table, c))
	}
}

// length is a text type's limit. Plain text has none.
func length(typ string) (int, bool) {
	if typ == "text" {
		return int(^uint(0) >> 1), true
	}
	n, ok := strings.CutPrefix(typ, "varchar(")
	if !ok {
		return 0, false
	}
	limit, err := strconv.Atoi(strings.TrimSuffix(n, ")"))
	return limit, err == nil
}

// scan finds the changes that could lose data, or fail on rows you have.
// It reads only the two schemas, so it assumes every table has rows.
func scan(old, new *Schema, allowed map[string]bool, fills map[string]string) []Risk {
	var risks []Risk
	add := func(what, why string, instead ...string) {
		risks = append(risks, Risk{What: what, Why: why, Instead: instead})
	}
	drafted := func(line string) { risks[len(risks)-1].Draft = line }
	expand := func(first, fill, last string) []string {
		return []string{
			"Use expand and contract:",
			"  1. " + first + " Run voc migrate.",
			"  2. " + fill,
			"  3. " + last + " voc cannot write this step yet.",
		}
	}

	for _, was := range old.Tables {
		t, ok := new.table(was.Name)
		if !ok {
			if !allowed[was.Label] {
				add(was.Label+" is gone", "Dropping the "+was.Name+" table deletes its rows.",
					"To delete them, add to "+ChangesFile+": remove "+was.Label,
					"voc cannot rename an entity yet.")
				drafted("# remove " + was.Label)
			}
			continue
		}
		var gone, fresh []Column
		for _, c := range was.Columns {
			if _, ok := t.column(c.Name); !ok {
				gone = append(gone, c)
			}
		}
		for _, c := range t.Columns {
			if _, ok := was.column(c.Name); !ok {
				fresh = append(fresh, c)
			}
		}
		// One column gone and one like it added looks like a rename.
		alike := func(list []Column, c Column) []Column {
			return slices.DeleteFunc(slices.Clone(list), func(x Column) bool {
				return x.Type != c.Type || x.References != c.References
			})
		}
		guessed := map[string]bool{}
		for _, c := range gone {
			if allowed[c.Label] {
				continue
			}
			likely := alike(fresh, c)
			add(c.Label+" is gone", "Dropping its column deletes the data in it.",
				"To delete it, add to "+ChangesFile+": remove "+c.Label)
			drafted("# remove " + c.Label)
			if len(likely) == 1 && len(alike(gone, c)) == 1 {
				to := likely[0].Label[strings.LastIndex(likely[0].Label, ".")+1:]
				line := Answer{Verb: "rename", Target: c.Label, Value: to}.String()
				risks[len(risks)-1].Instead = append(risks[len(risks)-1].Instead, "If you renamed it: "+line)
				drafted(line + "\n# Or, if it was not renamed:\n# remove " + c.Label)
				guessed[likely[0].Label] = true
			}
		}
		for _, c := range t.Columns {
			before, ok := was.column(c.Name)
			if !ok {
				if c.Name == "password_hash" {
					add("sign-in is new for "+t.Label, "Rows already in "+t.Name+" have no password.",
						"voc cannot write this change yet.")
					continue
				}
				if _, filled := fills[c.Label]; c.NotNull && c.Default == "" && !filled && !guessed[c.Label] {
					what, why := c.Label+" is new and required", "Rows already in "+t.Name+" would have no value for it."
					if c.References != "" {
						add(what, why, expand("Make it optional, with \"may have\".", "Give every existing row a value.",
							"Require it again, with \"has\".")...)
						risks[len(risks)-1].Instead = append(risks[len(risks)-1].Instead,
							"Or make the records: populate "+c.Label+" with one entity.<name> per entity.<name>")
					} else {
						add(what, why, "Add to "+ChangesFile+": populate "+c.Label+" with <value>")
						drafted(Answer{Verb: "populate", Target: c.Label}.String())
					}
				}
				continue
			}
			from, textBefore := length(before.Type)
			to, textAfter := length(c.Type)
			switch {
			case before.Type == c.Type:
			case textBefore && textAfter && to >= from:
			case textBefore && textAfter:
				add(c.Label+" has a shorter limit", "Longer values already saved would not fit.",
					"Keep the old limit.")
			default:
				add(c.Label+" changed type", "Saved values may not convert.",
					expand("Add a new field with the new type, as \"may have\".", "Copy the values across.",
						"Remove the old field.")...)
			}
			if _, filled := fills[c.Label]; c.NotNull && !before.NotNull && !filled {
				add(c.Label+" is now required", "Rows with no value would stop the migration.",
					"Add to "+ChangesFile+": populate "+c.Label+" with <value>")
				drafted(Answer{Verb: "populate", Target: c.Label}.String())
			}
			for _, v := range before.Values {
				if len(c.Values) > 0 && !slices.Contains(c.Values, v) {
					add(c.Label+" no longer allows "+v, "Rows with that value would break it.",
						"Keep the value in the list.")
				}
			}
			if len(c.Values) > 0 && len(before.Values) == 0 {
				add(c.Label+" now takes set values only", "Saved values may not be among them.", "Keep it as it was.")
			}
			if c.Min > before.Min {
				add(c.Label+" has a longer minimum", "Shorter values already saved would break it.",
					"Keep the old minimum.")
			}
		}
	}

	// empty reports a new column that starts with no value in any row.
	empty := func(table, column string) bool {
		t, _ := new.table(table)
		was, existed := old.table(table)
		if !existed {
			return true
		}
		c, _ := t.column(column)
		_, had := was.column(column)
		return !had && c.Default == ""
	}
	label := func(table, column string) string {
		t, _ := new.table(table)
		c, _ := t.column(column)
		return c.Label
	}
	for _, i := range new.Indexes {
		if i.Unique && !sameIndex(old, i) && !slices.ContainsFunc(i.Columns, func(c string) bool { return empty(i.Table, c) }) {
			add(label(i.Table, i.Columns[0])+" is now unique", "Two rows with the same value would stop the migration.",
				"Leave out \"unique\". voc cannot write this change yet.")
		}
	}
	for _, r := range new.Rules {
		// A foreign key skips rows with an empty column.
		if !r.foreign() || sameRule(old, r) || slices.ContainsFunc(r.Columns, func(c string) bool { return empty(r.Table, c) }) {
			continue
		}
		add(r.Note+" is new or changed", "Rows that already break it would stop the migration.",
			"Leave the rule out. voc cannot write this change yet.")
	}
	return risks
}
