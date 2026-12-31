package generate

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ChangesFile holds your answers to risky changes.
const ChangesFile = "changes.vf"

// An Answer is one line of the changes file.
type Answer struct {
	Verb   string // rename, remove or populate
	Target string // what it is about, such as entity.task.title
	Value  string // the new name, or the value to fill in
	Line   int
}

func (a Answer) String() string {
	switch a.Verb {
	case "rename":
		return "rename " + a.Target + " to " + a.Value
	case "populate":
		if a.Value == "" {
			return "populate " + a.Target + " with ?"
		}
		return "populate " + a.Target + " with " + strconv.Quote(a.Value)
	}
	return a.Verb + " " + a.Target
}

var (
	renameLine   = regexp.MustCompile(`^rename (entity\.[a-z0-9.-]+) to (?:entity\.[a-z0-9-]+\.)?([a-z0-9-]+)$`)
	removeLine   = regexp.MustCompile(`^remove (.+)$`)
	populateLine = regexp.MustCompile(`^populate (entity\.[a-z0-9.-]+)(?: with (?:\?|"([^"]*)"|([^" ?]+)))?$`)
)

// ParseChanges reads the changes file. A line starting with # is skipped.
func ParseChanges(text string) ([]Answer, error) {
	var out []Answer
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		a := Answer{Line: i + 1}
		if m := renameLine.FindStringSubmatch(line); m != nil {
			a.Verb, a.Target, a.Value = "rename", m[1], m[2]
		} else if m := populateLine.FindStringSubmatch(line); m != nil {
			a.Verb, a.Target, a.Value = "populate", m[1], m[2]+m[3]
		} else if m := removeLine.FindStringSubmatch(line); m != nil {
			a.Verb, a.Target = "remove", m[1]
		} else {
			return nil, fmt.Errorf("%s:%d: expected \"rename entity.<name>.<field> to <name>\", "+
				"\"remove entity.<name>.<field>\" or \"populate entity.<name>.<field> with <value>\"", ChangesFile, a.Line)
		}
		out = append(out, a)
	}
	return out, nil
}

// Draft is a changes file for you to finish. Removals are switched off.
func Draft(risks []Risk) string {
	out := "# Drafted by voc migrate. Check every line, then run voc migrate again.\n"
	for _, r := range risks {
		out += "\n# " + r.What + ". " + r.Why + "\n"
		switch {
		case r.Draft != "":
			out += r.Draft + "\n"
		default:
			out += "# There is no line for this yet.\n"
		}
	}
	return out
}

func (s *Schema) find(label string) (table, column int) {
	for i, t := range s.Tables {
		if t.Label == label {
			return i, -1
		}
		for j, c := range t.Columns {
			if c.Label == label {
				return i, j
			}
		}
	}
	return -1, -1
}

func (s *Schema) clone() *Schema {
	out, err := ReadSnapshot(Snapshot(s))
	if err != nil {
		panic(err) // it was just written
	}
	return out
}

// rename changes one column's name in the old schema.
// Indexes and constraints named after it move with it.
func rename(old, new *Schema, a Answer) (up, down []string, err error) {
	ti, ci := old.find(a.Target)
	label := a.Target[:strings.LastIndex(a.Target, ".")+1] + a.Value
	nt, nc := new.find(label)
	if ci < 0 || nc < 0 || new.Tables[nt].Name != old.Tables[ti].Name {
		return nil, nil, fmt.Errorf("%s:%d: rename needs %s before, and %s in your .vf files now",
			ChangesFile, a.Line, a.Target, label)
	}
	table := old.Tables[ti].Name
	was, is := old.Tables[ti].Columns[ci], new.Tables[nt].Columns[nc]
	move := func(format, from, to string) {
		if from != to {
			up = append(up, fmt.Sprintf(format, from, to))
			down = append(down, fmt.Sprintf(format, to, from))
		}
	}
	constraint := "ALTER TABLE " + table + " RENAME CONSTRAINT %s TO %s;\n"

	move("ALTER TABLE "+table+" RENAME COLUMN %s TO %s;\n", was.Name, is.Name)
	if was.check() != "" {
		move(constraint, objectName(table, was.Name, "check"), objectName(table, is.Name, "check"))
	}
	if was.References != "" {
		move(constraint, objectName(table, was.Name, "fkey"), objectName(table, is.Name, "fkey"))
	}
	renamed := was
	renamed.Name, renamed.Label = is.Name, is.Label
	old.Tables[ti].Columns[ci] = renamed

	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(strings.Trim(was.Name, `"`)) + `\b`)
	to := strings.Trim(is.Name, `"`)
	mapped := func(columns []string) []string {
		out := slices.Clone(columns)
		for i := range out {
			if out[i] == was.Name {
				out[i] = is.Name
			}
		}
		return out
	}
	for i, index := range old.Indexes {
		if index.Table != table || !slices.Contains(index.Columns, was.Name) {
			continue
		}
		old.Indexes[i].Columns = mapped(index.Columns)
		j := slices.IndexFunc(new.Indexes, func(n Index) bool {
			return n.Table == table && n.Unique == index.Unique && slices.Equal(n.Columns, mapped(index.Columns))
		})
		if j >= 0 {
			move("ALTER INDEX %s RENAME TO %s;\n", index.Name, new.Indexes[j].Name)
			old.Indexes[i] = new.Indexes[j]
		}
	}
	for i, r := range old.Rules {
		columns := r.Columns
		if r.Table == table {
			columns = mapped(columns)
		}
		definition := word.ReplaceAllString(r.Definition, to)
		j := slices.IndexFunc(new.Rules, func(n Constraint) bool {
			return n.Table == r.Table && slices.Equal(n.Columns, columns) && n.Definition == definition
		})
		if j >= 0 && (r.Definition != definition || !slices.Equal(r.Columns, columns)) {
			if r.Name != new.Rules[j].Name {
				up = append(up, fmt.Sprintf("ALTER TABLE %s RENAME CONSTRAINT %s TO %s;\n", r.Table, r.Name, new.Rules[j].Name))
				down = append(down, fmt.Sprintf("ALTER TABLE %s RENAME CONSTRAINT %s TO %s;\n", r.Table, new.Rules[j].Name, r.Name))
			}
			old.Rules[i] = new.Rules[j]
		}
	}
	return up, down, nil
}

// fill checks that a value can go into the column.
func fill(c Column, a Answer) error {
	at := fmt.Sprintf("%s:%d: %s", ChangesFile, a.Line, a.Target)
	switch limit, text := length(c.Type); {
	case c.References != "":
		return fmt.Errorf("%s is a link, and voc cannot populate a link yet", at)
	case len(c.Values) > 0 && !slices.Contains(c.Values, quoteSQL(a.Value)):
		return fmt.Errorf("%s takes one of %s", at, strings.Join(c.Values, ", "))
	case len(c.Values) == 0 && text && len([]rune(a.Value)) > limit:
		return fmt.Errorf("%s takes at most %d characters", at, limit)
	case c.Min > 0 && len([]rune(a.Value)) < c.Min:
		return fmt.Errorf("%s takes at least %d characters", at, c.Min)
	}
	return nil
}
