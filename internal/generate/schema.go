package generate

import (
	"fmt"
	"slices"
	"strings"
)

// A Schema is the database the model asks for.
// The snapshot file keeps the last one that has a migration.
type Schema struct {
	Tables  []Table      `json:"tables"`
	Indexes []Index      `json:"indexes,omitempty"`
	Rules   []Constraint `json:"rules,omitempty"`
	// Triggers keep rules that no constraint can.
	Triggers []Trigger `json:"triggers,omitempty"`
}

// A Trigger is a function and the trigger that calls it, both one name.
type Trigger struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

// Dropping the function takes its trigger along, whatever the table is now.
func (t Trigger) drop() string { return fmt.Sprintf("DROP FUNCTION IF EXISTS %s() CASCADE;\n", t.Name) }

type Table struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"` // how your .vf files say it
	Columns []Column `json:"columns"`
	Primary string   `json:"primaryKey,omitempty"` // over two columns
}

type Column struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Key     string   `json:"key,omitempty"`
	NotNull bool     `json:"notNull,omitempty"`
	Default string   `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"` // an enum's values, quoted
	Min     int      `json:"min,omitempty"`
	// References is the foreign key clause.
	References string `json:"references,omitempty"`
	// Late keys are added once every table exists.
	Late    bool   `json:"late,omitempty"`
	comment string // only written to the first migration
}

type Index struct {
	Table   string   `json:"table"`
	Name    string   `json:"name"`
	SQL     string   `json:"sql"`
	Unique  bool     `json:"unique,omitempty"`
	Columns []string `json:"columns"`
}

// A Constraint keeps an entity's rule.
type Constraint struct {
	Table      string   `json:"table"`
	Name       string   `json:"name"`
	Definition string   `json:"definition"`
	Note       string   `json:"note,omitempty"`
	Columns    []string `json:"columns"`
}

func (c Constraint) foreign() bool { return strings.HasPrefix(c.Definition, "FOREIGN KEY") }

func (c Column) check() string {
	switch {
	case len(c.Values) > 0:
		return fmt.Sprintf("%s IN (%s)", c.Name, strings.Join(c.Values, ", "))
	case c.Min > 0:
		return fmt.Sprintf("char_length(%s) >= %d", c.Name, c.Min)
	}
	return ""
}

// definition is everything after the column's name.
func (c Column) definition() string {
	def := c.Type
	if c.Key != "" {
		def += " " + c.Key
	}
	if c.NotNull {
		def += " NOT NULL"
	}
	if c.Default != "" {
		def += " DEFAULT " + c.Default
	}
	if check := c.check(); check != "" {
		def += " CHECK (" + check + ")"
	}
	if c.References != "" && !c.Late {
		def += " " + c.References
	}
	return def
}

// objectName is the name PostgreSQL gives an unnamed constraint.
func objectName(table, column, label string) string {
	table, column = strings.Trim(table, `"`), strings.Trim(column, `"`)
	for len(table)+len(column)+len(label)+2 > 63 {
		if len(table) > len(column) {
			table = table[:len(table)-1]
		} else {
			column = column[:len(column)-1]
		}
	}
	return table + "_" + column + "_" + label
}

func addForeignKey(table string, c Column) string {
	return fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) %s;\n",
		table, objectName(table, c.Name, "fkey"), c.Name, c.References)
}

func dropConstraint(table, name string) string {
	return fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;\n", table, name)
}

func addRule(r Constraint) string {
	note := ""
	if r.Note != "" {
		note = "-- " + r.Note + "\n"
	}
	gap := " "
	if r.foreign() {
		gap = "\n    "
	}
	return fmt.Sprintf("%sALTER TABLE %s ADD CONSTRAINT %s%s%s;\n", note, r.Table, r.Name, gap, r.Definition)
}

// create writes one CREATE TABLE, with the column types lined up.
func (t Table) create() string {
	width := 0
	for _, c := range t.Columns {
		width = max(width, len(c.Name))
	}
	var lines []string
	for _, c := range t.Columns {
		line := fmt.Sprintf("    %-*s %s", width, c.Name, c.definition())
		if c.comment != "" && !c.Late {
			line = "    -- " + c.comment + "\n" + line
		}
		lines = append(lines, line)
	}
	if t.Primary != "" {
		lines = append(lines, "    PRIMARY KEY ("+t.Primary+")")
	}
	return fmt.Sprintf("CREATE TABLE %s (\n%s\n);\n", t.Name, strings.Join(lines, ",\n"))
}

// first is the migration that builds the whole schema.
func (s *Schema) first() string {
	var tables, drops []string
	var keys, unlinks, indexes, rules strings.Builder
	for _, t := range s.Tables {
		tables = append(tables, t.create())
		drops = append(drops, "DROP TABLE "+t.Name+";\n")
		for _, c := range t.Columns {
			if c.Late {
				keys.WriteString(addForeignKey(t.Name, c))
				unlinks.WriteString(dropConstraint(t.Name, objectName(t.Name, c.Name, "fkey")))
			}
		}
	}
	for _, i := range s.Indexes {
		indexes.WriteString(i.SQL)
	}
	for _, r := range s.Rules {
		rules.WriteString(addRule(r))
		if r.foreign() {
			unlinks.WriteString(dropConstraint(r.Table, r.Name))
		}
	}
	var triggers, functions strings.Builder
	for _, t := range s.Triggers {
		triggers.WriteString(t.SQL)
		functions.WriteString(t.drop())
	}
	up := "-- +goose Up\n" + strings.Join(tables, "\n")
	for _, block := range []string{keys.String(), indexes.String(), rules.String(), triggers.String()} {
		if block != "" {
			up += "\n" + block
		}
	}
	slices.Reverse(drops)
	return up + "\n-- +goose Down\n" + unlinks.String() + strings.Join(drops, "") + functions.String()
}
