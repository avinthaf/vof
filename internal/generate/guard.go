package generate

import (
	"fmt"
	"strings"

	"vof/internal/model"
)

// selfTable names the pairs of an entity with its own kind, and their columns.
func selfTable(e *model.Entity) (table, one, other string) {
	table = snake(e.Plural) + "_" + snake(e.Plural)
	return table, snake(e.Name) + "_id", "other_" + snake(e.Name) + "_id"
}

// guard is one trigger that refuses a change to linked records.
type guard struct {
	name, table, when, events string
	body, message             string
}

func (g guard) trigger(title string) Trigger {
	return Trigger{Name: g.name, SQL: fmt.Sprintf(`-- %s
-- +goose StatementBegin
CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
%s
        RAISE EXCEPTION %s USING ERRCODE = 'check_violation', CONSTRAINT = '%s';
    END IF;
    RETURN %s;
END $$;
-- +goose StatementEnd
CREATE TRIGGER %s %s %s ON %s
    FOR EACH ROW EXECUTE FUNCTION %s();
`, title, g.name, g.body, quoteSQL(strings.ReplaceAll(g.message, "%", "%%")), g.name,
		map[string]string{"BEFORE": "NEW", "AFTER": "NULL"}[g.when], g.name, g.when, g.events, g.table, g.name)}
}

// The names of the triggers, which also name their refusals.
func selfLinkName(e *model.Entity, r model.Reference) string {
	return limited(fmt.Sprintf("%s_%s_self", snake(e.Plural), snake(r.Name)))
}

func selfPairName(e *model.Entity) string {
	table, _, _ := selfTable(e)
	return limited(table + "_self")
}

func twiceName(e *model.Entity) string {
	table, _, _ := selfTable(e)
	return limited(table + "_twice")
}

func loopName(g *model.Guard) string {
	if g.Link != nil {
		return limited(fmt.Sprintf("%s_%s_loop", snake(g.Entity.Plural), snake(g.Link.Name)))
	}
	table, _, _ := selfTable(g.Entity)
	return limited(fmt.Sprintf("%s_%s_%s_loop", table, snake(g.Field),
		unsafeName.ReplaceAllString(strings.ToLower(g.Value), "_")))
}

// sameNames are the triggers on the records, and on their pairs.
func sameNames(g *model.Guard) (records, pairs string) {
	table, _, _ := selfTable(g.Entity)
	return limited(fmt.Sprintf("%s_linked_same_%s", snake(g.Entity.Plural), snake(g.Same.Name))),
		limited(fmt.Sprintf("%s_same_%s", table, snake(g.Same.Name)))
}

func selfRefusal(e *model.Entity) string {
	return fmt.Sprintf("%s %s cannot link to itself", strings.ToUpper(article(e.Name)[:1])+article(e.Name)[1:], words(e.Name))
}

func twiceRefusal(e *model.Entity) string {
	return fmt.Sprintf("these %s are already linked", words(e.Plural))
}

// bothWays is SQL that holds when a pair row reads the same from either end.
func bothWays(p *model.ManyToMany, row string) string {
	var out []string
	for _, f := range p.Fields {
		if len(f.BothWays) == 0 {
			continue
		}
		var values []string
		for _, v := range f.BothWays {
			values = append(values, quoteSQL(v))
		}
		out = append(out, fmt.Sprintf("COALESCE(%s.%s, '') IN (%s)", row, ident(f.Name), strings.Join(values, ", ")))
	}
	return strings.Join(out, " OR ")
}

// lock makes two changes that could break a rule together take turns.
func lock(name string) string {
	return fmt.Sprintf("    PERFORM pg_advisory_xact_lock(hashtext('%s'));\n", name)
}

// guards refuse bad links in the database, and list what the app says then.
func guards(m *model.Model) (out []Trigger, refusals []keepData) {
	add := func(g guard, title string) {
		out = append(out, g.trigger(title))
		refusals = append(refusals, keepData{g.name, g.message})
	}
	for _, e := range m.Entities {
		upper, table := strings.ToUpper(e.Name)+" ENTITY", ident(e.Plural)
		for _, r := range model.SelfLinks(e) {
			name := selfLinkName(e, r)
			add(guard{name: name, table: table, when: "BEFORE", events: "INSERT OR UPDATE",
				body:    fmt.Sprintf("    IF NEW.%s_id = NEW.id THEN", snake(r.Name)),
				message: selfRefusal(e)}, upper+" links to itself")
		}
		p := m.SelfPairs(e)
		if p == nil {
			continue
		}
		pairs, one, other := selfTable(e)
		add(guard{name: selfPairName(e), table: pairs, when: "BEFORE", events: "INSERT OR UPDATE",
			body:    fmt.Sprintf("    IF NEW.%s = NEW.%s THEN", one, other),
			message: selfRefusal(e)}, upper+" links to itself")
		if bothWays(p, "NEW") != "" {
			name := twiceName(e)
			add(guard{name: name, table: pairs, when: "AFTER", events: "INSERT OR UPDATE",
				body: lock(name) + fmt.Sprintf(`    IF EXISTS (SELECT 1 FROM %s p WHERE p.%s = NEW.%s AND p.%s = NEW.%s
        AND (%s OR %s)) THEN`, pairs, one, other, other, one, bothWays(p, "p"), bothWays(p, "NEW")),
				message: twiceRefusal(e)}, upper+" links that work both ways")
		}
	}

	for _, g := range m.Guards {
		e := g.Entity
		title, table := strings.ToUpper(e.Name)+" ENTITY "+g.Name, ident(e.Plural)
		pairs, one, other := selfTable(e)
		switch {
		case g.Link != nil:
			name, column := loopName(g), snake(g.Link.Name)+"_id"
			add(guard{name: name, table: table, when: "AFTER", events: "INSERT OR UPDATE OF " + column,
				body: fmt.Sprintf("    IF NEW.%s IS NULL THEN\n        RETURN NULL;\n    END IF;\n", column) + lock(name) +
					fmt.Sprintf(`    IF EXISTS (
        WITH RECURSIVE above(id) AS (
            SELECT NEW.%[1]s
            UNION
            SELECT t.%[1]s FROM %[2]s t JOIN above a ON t.id = a.id WHERE t.%[1]s IS NOT NULL
        )
        SELECT 1 FROM above WHERE id = NEW.id) THEN`, column, table),
				message: g.Message}, title)
		case g.Pair != nil:
			name, column, value := loopName(g), ident(g.Field), quoteSQL(g.Value)
			add(guard{name: name, table: pairs, when: "AFTER", events: "INSERT OR UPDATE",
				body: fmt.Sprintf("    IF NEW.%s IS DISTINCT FROM %s THEN\n        RETURN NULL;\n    END IF;\n", column, value) +
					lock(name) + fmt.Sprintf(`    IF EXISTS (
        WITH RECURSIVE reached(id) AS (
            SELECT NEW.%[3]s
            UNION
            SELECT p.%[3]s FROM %[1]s p JOIN reached r ON p.%[2]s = r.id WHERE p.%[4]s = %[5]s
        )
        SELECT 1 FROM reached WHERE id = NEW.%[2]s) THEN`, pairs, one, other, column, value),
				message: g.Message}, title)
		default:
			records, paired := sameNames(g)
			shared := snake(g.Same.Name) + "_id"
			columns, near := []string{shared}, []string{}
			var locks strings.Builder
			for _, r := range model.SelfLinks(e) {
				column := snake(r.Name) + "_id"
				columns = append(columns, column)
				near = append(near, fmt.Sprintf("t.id = NEW.%s OR t.%s = NEW.id", column, column))
				// Holding the other record keeps its value still.
				fmt.Fprintf(&locks, "    PERFORM 1 FROM %s WHERE id = NEW.%s FOR SHARE;\n", table, column)
			}
			if m.SelfPairs(e) != nil {
				near = append(near, fmt.Sprintf("t.id IN (SELECT %s FROM %s WHERE %s = NEW.id)", other, pairs, one),
					fmt.Sprintf("t.id IN (SELECT %s FROM %s WHERE %s = NEW.id)", one, pairs, other))
			}
			add(guard{name: records, table: table, when: "AFTER", events: "INSERT OR UPDATE OF " + strings.Join(columns, ", "),
				body: locks.String() + fmt.Sprintf(`    IF EXISTS (SELECT 1 FROM %s t WHERE t.%s <> NEW.%s
        AND (%s)) THEN`, table, shared, shared, strings.Join(near, "\n            OR ")),
				message: g.Message}, title)
			if m.SelfPairs(e) == nil {
				continue
			}
			add(guard{name: paired, table: pairs, when: "AFTER", events: "INSERT OR UPDATE",
				body: fmt.Sprintf(`    PERFORM 1 FROM %[1]s WHERE id IN (NEW.%[2]s, NEW.%[3]s) FOR SHARE;
    IF EXISTS (SELECT 1 FROM %[1]s a, %[1]s b
        WHERE a.id = NEW.%[2]s AND b.id = NEW.%[3]s AND a.%[4]s <> b.%[4]s) THEN`, table, one, other, shared),
				message: g.Message}, title)
		}
	}
	return out, refusals
}
