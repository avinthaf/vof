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
func Migration(old, new *Schema) (string, []Risk) {
	if risks := scan(old, new); len(risks) > 0 {
		return "", risks
	}
	up := statements(old, new)
	if up == "" {
		return "", nil
	}
	return "-- +goose Up\n" + up + "\n-- +goose Down\n" + statements(new, old), nil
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
func statements(from, to *Schema) string {
	var drops, creates, columns, keys, indexes, rules strings.Builder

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
				fmt.Fprintf(&columns, "ALTER TABLE %s ADD COLUMN %s %s;\n", t.Name, c.Name, c.definition())
				if c.Late {
					keys.WriteString(addForeignKey(t.Name, c))
				}
				continue
			}
			alter(&columns, &keys, t.Name, was, c)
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
	for _, b := range []*strings.Builder{&drops, &creates, &columns, &keys, &indexes, &rules} {
		if b.Len() > 0 {
			blocks = append(blocks, b.String())
		}
	}
	return strings.Join(blocks, "\n")
}

// alter changes one column that both schemas have.
func alter(columns, keys *strings.Builder, table string, was, c Column) {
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
func scan(old, new *Schema) []Risk {
	var risks []Risk
	add := func(what, why string, instead ...string) {
		risks = append(risks, Risk{what, why, instead})
	}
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
			add(was.Label+" is gone", "Dropping the "+was.Name+" table deletes its rows.",
				"Put it back. voc cannot remove things yet.",
				"If you renamed it, voc cannot rename things yet either.")
			continue
		}
		var gone, fresh []string
		for _, c := range was.Columns {
			if _, ok := t.column(c.Name); !ok {
				gone = append(gone, c.Label)
			}
		}
		for _, c := range t.Columns {
			if _, ok := was.column(c.Name); !ok {
				fresh = append(fresh, c.Label)
			}
		}
		for _, label := range gone {
			instead := []string{"Keep the old line until you no longer need the data.",
				"voc cannot remove things yet."}
			if len(fresh) > 0 {
				instead = append(instead, "If you renamed it to "+strings.Join(fresh, " or ")+", voc cannot rename things yet.")
			}
			add(label+" is gone", "Dropping its column deletes the data in it.", instead...)
		}

		for _, c := range t.Columns {
			before, ok := was.column(c.Name)
			if !ok {
				if c.Name == "password_hash" {
					add("sign-in is new for "+t.Label, "Rows already in "+t.Name+" have no password.",
						"voc cannot write this change yet.")
					continue
				}
				if c.NotNull && c.Default == "" {
					add(c.Label+" is new and required", "Rows already in "+t.Name+" would have no value for it.",
						expand("Make it optional, with \"may have\".", "Give every existing row a value.",
							"Require it again, with \"has\".")...)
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
			if c.NotNull && !before.NotNull {
				add(c.Label+" is now required", "Rows with no value would stop the migration.",
					"Keep it optional. voc cannot write this change yet.")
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
