package generate

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Each makes one new record per group, to fill a required link.
type Each struct {
	New, Per string // such as entity.board per entity.team
	Set      []Assign
	Joins    []EveryJoin
}

// Assign gives a new record's field a value, or links it to its group.
type Assign struct {
	Field, Value string
	Group        bool // the value is the group, not text
}

// EveryJoin pairs a new record with everyone in its group.
type EveryJoin struct {
	Member, Field, Value string
}

var (
	eachLine   = regexp.MustCompile(`^populate (entity\.[a-z0-9.-]+) with one (entity\.[a-z0-9-]+) per (entity\.[a-z0-9-]+)(?: with)?(.*)$`)
	assignPart = regexp.MustCompile(`^\s*([a-z0-9-]+) = (?:"([^"]*)"|(entity(?:\.[a-z0-9-]+)+))\s*(?:,|$)`)
	joinLine   = regexp.MustCompile(`^\s*(entity\.[a-z0-9-]+) to every (entity\.[a-z0-9-]+) in (entity\.[a-z0-9-]+)(?: with ([a-z0-9-]+) "([^"]*)")?\s*$`)
)

// parseEach reads a joined "populate ... per ..." statement.
func parseEach(statement string) (target string, each *Each, err error) {
	m := eachLine.FindStringSubmatch(statement)
	if m == nil {
		return "", nil, nil
	}
	each = &Each{New: m[2], Per: m[3]}
	parts := strings.Split(m[4], " then link ")
	for rest := parts[0]; strings.TrimSpace(rest) != ""; {
		a := assignPart.FindStringSubmatch(rest)
		if a == nil {
			return "", nil, fmt.Errorf(`expected <field> = "value" or <field> = %s, found %q`, each.Per, strings.TrimSpace(rest))
		}
		set := Assign{Field: a[1], Value: a[2], Group: a[3] != ""}
		// "entity.team", or a path ending in it, such as "entity.task.team".
		if set.Group && !strings.HasSuffix(a[3], "."+strings.TrimPrefix(each.Per, "entity.")) && a[3] != each.Per {
			return "", nil, fmt.Errorf("%s can only be set to text or %s", set.Field, each.Per)
		}
		each.Set = append(each.Set, set)
		rest = rest[len(a[0]):]
	}
	for _, part := range parts[1:] {
		j := joinLine.FindStringSubmatch(part)
		if j == nil || j[1] != each.New || j[3] != each.Per {
			return "", nil, fmt.Errorf("write \"then link %s to every entity.<name> in %s\"", each.New, each.Per)
		}
		each.Joins = append(each.Joins, EveryJoin{j[2], j[4], j[5]})
	}
	return m[1], each, nil
}

// linkTo finds the one column of a table that points at another.
func linkTo(t Table, target Table) (Column, error) {
	found := slices.DeleteFunc(slices.Clone(t.Columns), func(c Column) bool {
		return !strings.HasPrefix(c.References, "REFERENCES "+target.Name+" ")
	})
	if len(found) != 1 {
		return Column{}, fmt.Errorf("%s needs exactly one link to %s", t.Label, target.Label)
	}
	return found[0], nil
}

// fillEach is the SQL that makes the records and points the old rows at them.
func fillEach(old, new *Schema, a Answer) (string, error) {
	each := a.Each
	table := func(s *Schema, label string) (Table, error) {
		t, c := s.find(label)
		if t < 0 || c >= 0 {
			return Table{}, fmt.Errorf("there is no %s", label)
		}
		return s.Tables[t], nil
	}
	ti, ci := new.find(a.Target)
	rows := new.Tables[ti]
	link := rows.Columns[ci]
	made, err := table(new, each.New)
	if err != nil {
		return "", err
	}
	if _, c := old.find(each.New); c >= 0 || !strings.HasPrefix(link.References, "REFERENCES "+made.Name+" ") {
		return "", fmt.Errorf("%s is not a link to %s", a.Target, each.New)
	}
	group, err := table(new, each.Per)
	if err != nil {
		return "", err
	}
	// The old rows still say which group they belong to.
	before, err := table(old, rows.Label)
	if err != nil {
		return "", err
	}
	was, err := linkTo(before, group)
	if err != nil {
		return "", err
	}

	columns, values := []string{"id"}, []string{"target"}
	given := map[string]bool{}
	for _, set := range each.Set {
		_, c := new.find(each.New + "." + set.Field)
		if c < 0 {
			return "", fmt.Errorf("%s has no %q", each.New, set.Field)
		}
		column := made.Columns[c]
		value := "source"
		if set.Group {
			if !strings.HasPrefix(column.References, "REFERENCES "+group.Name+" ") {
				return "", fmt.Errorf("%s.%s is not a link to %s", each.New, set.Field, each.Per)
			}
		} else {
			if err := fill(column, Answer{Target: column.Label, Value: set.Value, Line: a.Line}); err != nil {
				return "", err
			}
			value = quoteSQL(set.Value)
		}
		given[column.Name] = true
		columns, values = append(columns, column.Name), append(values, value)
	}
	for _, c := range made.Columns {
		if c.NotNull && c.Default == "" && c.Key == "" && !given[c.Name] {
			return "", fmt.Errorf("%s is required: set it in the populate lines", c.Label)
		}
	}

	out := fmt.Sprintf("-- One %s for each %s.\n", words(strings.TrimPrefix(each.New, "entity.")),
		words(strings.TrimPrefix(each.Per, "entity."))) +
		fmt.Sprintf("CREATE TEMPORARY TABLE vof_fill ON COMMIT DROP AS\n"+
			"    SELECT id AS source, nextval(pg_get_serial_sequence(%s, 'id')) AS target FROM %s;\n",
			quoteSQL(made.Name), group.Name) +
		fmt.Sprintf("INSERT INTO %s (%s) OVERRIDING SYSTEM VALUE\n    SELECT %s FROM vof_fill;\n",
			made.Name, strings.Join(columns, ", "), strings.Join(values, ", ")) +
		fmt.Sprintf("UPDATE %s SET %s = f.target FROM vof_fill f WHERE %s.%s = f.source;\n",
			rows.Name, link.Name, rows.Name, was.Name)

	for _, join := range each.Joins {
		member, err := table(new, join.Member)
		if err != nil {
			return "", err
		}
		belongs, err := linkTo(member, group)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(new.Tables, func(t Table) bool {
			return t.Primary != "" && (t.Label == each.New+" and "+join.Member || t.Label == join.Member+" and "+each.New)
		})
		if i < 0 {
			return "", fmt.Errorf("%s and %s need \"many\" of each other", each.New, join.Member)
		}
		pairs := new.Tables[i]
		var sides [2]string // the new record's column, then the member's
		for _, c := range pairs.Columns[:2] {
			if strings.HasPrefix(c.References, "REFERENCES "+made.Name+" ") {
				sides[0] = c.Name
			} else {
				sides[1] = c.Name
			}
		}
		columns, values := sides[0]+", "+sides[1], "f.target, m.id"
		for _, c := range pairs.Columns[2:] {
			switch {
			case c.Label == pairs.Label+"."+join.Field:
				if err := fill(c, Answer{Target: c.Label, Value: join.Value, Line: a.Line}); err != nil {
					return "", err
				}
				columns, values = columns+", "+c.Name, values+", "+quoteSQL(join.Value)
				join.Field = ""
			case c.NotNull && c.Default == "":
				return "", fmt.Errorf("add \"with %s\": it is required and has no default", c.Label)
			}
		}
		if join.Field != "" {
			return "", fmt.Errorf("the link between %s and %s has no %s", each.New, join.Member, strconv.Quote(join.Field))
		}
		out += fmt.Sprintf("INSERT INTO %s (%s)\n    SELECT %s FROM vof_fill f JOIN %s m ON m.%s = f.source;\n",
			pairs.Name, columns, values, member.Name, belongs.Name)
	}
	return out + "DROP TABLE vof_fill;\n", nil
}
