package generate

import (
	"fmt"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// keptText writes a value the way the history stores it.
func keptText(f *parser.Field, column string) string {
	kind := ""
	if f != nil {
		kind = f.Type
	}
	switch kind {
	case "date":
		return fmt.Sprintf("to_char(%s, 'YYYY-MM-DD')", column)
	case "datetime":
		return fmt.Sprintf(`to_char(%s AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`, column)
	case "time": // days:hours:minutes
		minutes := fmt.Sprintf("(extract(epoch FROM %s)::bigint / 60)", column)
		days := fmt.Sprintf("(%s / 1440)::text", minutes)
		return fmt.Sprintf("lpad(%s, greatest(2, length(%s)), '0') || ':' || "+
			"lpad((%s / 60 %% 24)::text, 2, '0') || ':' || lpad((%s %% 60)::text, 2, '0')", days, days, minutes, minutes)
	}
	return column + "::text"
}

// nameIn reads what people call a record, from a row such as NEW.
func nameIn(m *model.Model, e *model.Entity, row string) string {
	if label := m.Label(e); label != "" {
		return fmt.Sprintf("COALESCE(%s.%s::text, '')", row, ident(label))
	}
	return "''"
}

// histories record changes in the database, so no request can skip it.
func histories(m *model.Model) []Trigger {
	byName := map[string]*model.Entity{}
	for _, e := range m.Entities {
		byName[e.Name] = e
	}
	var out []Trigger
	for _, e := range m.Entities {
		if !e.Logs() {
			continue
		}
		table, name := ident(e.Plural), snake(e.Plural)+"_history"
		logs, key := snake(e.Name)+"_logs", snake(e.Name)+"_id"
		who := "''"
		if label := m.Label(m.SignIn); label != "" {
			who = fmt.Sprintf("COALESCE((SELECT %s::text FROM %s WHERE id = v_actor), '')",
				ident(label), ident(m.SignIn.Plural))
		}
		var body strings.Builder
		if e.LogDeletion {
			fmt.Fprintf(&body, `    IF TG_OP = 'DELETE' THEN
        INSERT INTO %s (%s, actor_id, actor_name, record_name, action)
        VALUES (OLD.id, v_actor, v_who, %s, 'deleted');
        RETURN OLD;
    END IF;
`, logs, key, nameIn(m, e, "OLD"))
		}
		line := func(when, action, field, from, fromName, to, toName string) {
			fmt.Fprintf(&body, `    IF %s THEN
        INSERT INTO %s (%s, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        VALUES (NEW.id, v_actor, v_who, %s, %s, %s,
            %s, %s,
            %s, %s);
    END IF;
`, when, logs, key, nameIn(m, e, "NEW"), quoteSQL(action), quoteSQL(field), from, fromName, to, toName)
		}
		changes := false
		for _, l := range e.Log {
			if l.Pair != nil {
				continue // kept with the pair, below
			}
			changes = true
			column := ""
			var target *model.Entity
			if l.Link != nil {
				column, target = snake(l.Name)+"_id", byName[l.Link.Target]
			} else {
				column = ident(l.Name)
			}
			linked := func(row string) string {
				if target == nil || m.Label(target) == "" {
					return "NULL"
				}
				return fmt.Sprintf("(SELECT COALESCE(%s::text, '') FROM %s WHERE id = %s.%s)",
					ident(m.Label(target)), ident(target.Plural), row, column)
			}
			to := keptText(l.Field, "NEW."+column)
			if e.LogCreation {
				line(fmt.Sprintf("TG_OP = 'INSERT' AND COALESCE(NEW.%s::text, '') <> ''", column),
					"created", l.Name, "NULL", "NULL", to, linked("NEW"))
			}
			line(fmt.Sprintf("TG_OP = 'UPDATE' AND OLD.%[1]s IS DISTINCT FROM NEW.%[1]s", column),
				"changed", l.Name, keptText(l.Field, "OLD."+column), linked("OLD"), to, linked("NEW"))
		}

		sql := fmt.Sprintf(`-- %s ENTITY history
-- +goose StatementBegin
CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    -- Who is signed in. Empty when nobody is.
    v_actor bigint := NULLIF(current_setting('vof.actor', true), '')::bigint;
    v_who   text := %s;
BEGIN
%s    RETURN NULL;
END $$;
-- +goose StatementEnd
`, strings.ToUpper(e.Name), name, who, body.String())
		var events []string
		if e.LogCreation {
			events = append(events, "INSERT")
		}
		if changes {
			events = append(events, "UPDATE")
		}
		if len(events) > 0 {
			sql += fmt.Sprintf("CREATE TRIGGER %s AFTER %s ON %s\n    FOR EACH ROW EXECUTE FUNCTION %s();\n",
				name, strings.Join(events, " OR "), table, name)
		}
		// Before, so the record can still be named.
		if e.LogDeletion {
			sql += fmt.Sprintf("CREATE TRIGGER %s_delete BEFORE DELETE ON %s\n    FOR EACH ROW EXECUTE FUNCTION %s();\n",
				name, table, name)
		}
		if len(events) > 0 || e.LogDeletion {
			out = append(out, Trigger{Name: name, SQL: sql})
		}
		out = append(out, pairHistory(m, e, who)...)
	}
	return out
}

// pairHistory records links to the same kind, on both records.
func pairHistory(m *model.Model, e *model.Entity, who string) []Trigger {
	var body strings.Builder
	var pairs *model.ManyToMany
	table, one, other := selfTable(e)
	logs, key := snake(e.Name)+"_logs", snake(e.Name)+"_id"
	label := func(row string) string {
		if m.Label(e) == "" {
			return "''"
		}
		return fmt.Sprintf("COALESCE(%s.%s::text, '')", row, ident(m.Label(e)))
	}
	for _, l := range e.Log {
		if l.Pair == nil {
			continue
		}
		pairs = l.Pair
		column := ident(l.Name)
		// The far end of a one-way link is told it points at them.
		var far string
		if len(l.Field.BothWays) > 0 {
			var values []string
			for _, v := range l.Field.BothWays {
				values = append(values, quoteSQL(v))
			}
			far = fmt.Sprintf("CASE WHEN COALESCE(v_to, v_from) IN (%s) THEN %s ELSE %s END",
				strings.Join(values, ", "), quoteSQL(l.Name), quoteSQL("incoming "+l.Name))
		} else {
			far = quoteSQL("incoming " + l.Name)
		}
		fmt.Fprintf(&body, `    v_from := NULL;
    v_to := NULL;
    IF TG_OP <> 'INSERT' THEN
        v_from := %s;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        v_to := %s;
    END IF;
    IF v_from IS DISTINCT FROM v_to THEN
        INSERT INTO %s (%s, actor_id, actor_name, record_name, action, field, from_value, from_name, to_value, to_name)
        SELECT a.id, v_actor, v_who, %s, 'changed', side.field,
            v_from, CASE WHEN v_from IS NOT NULL THEN %s END,
            v_to, CASE WHEN v_to IS NOT NULL THEN %s END
        FROM (VALUES (v_one, v_other, %s), (v_other, v_one, %s)) side (me, them, field)
        JOIN %s a ON a.id = side.me
        JOIN %s b ON b.id = side.them;
    END IF;
`, keptText(l.Field, "OLD."+column), keptText(l.Field, "NEW."+column), logs, key, label("a"), label("b"), label("b"),
			quoteSQL(l.Name), far, ident(e.Plural), ident(e.Plural))
	}
	if pairs == nil {
		return nil
	}
	name, unlink := limited(table+"_history"), limited(table+"_unlink")
	return []Trigger{
		{Name: name, SQL: fmt.Sprintf(`-- %s ENTITY history of links
-- +goose StatementBegin
CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    -- Who is signed in. Empty when nobody is.
    v_actor bigint := NULLIF(current_setting('vof.actor', true), '')::bigint;
    v_who   text := %s;
    v_one   bigint;
    v_other bigint;
    v_from  text;
    v_to    text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        v_one := OLD.%[4]s;
        v_other := OLD.%[5]s;
    ELSE
        v_one := NEW.%[4]s;
        v_other := NEW.%[5]s;
    END IF;
%[6]s    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER %[2]s AFTER INSERT OR UPDATE OR DELETE ON %[7]s
    FOR EACH ROW EXECUTE FUNCTION %[2]s();
`, strings.ToUpper(e.Name), name, who, one, other, body.String(), table)},
		// Unlinked first, while the record can still be named.
		{Name: unlink, SQL: fmt.Sprintf(`-- %s ENTITY history of links
-- +goose StatementBegin
CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM %s WHERE %s = OLD.id OR %s = OLD.id;
    RETURN OLD;
END $$;
-- +goose StatementEnd
CREATE TRIGGER %s BEFORE DELETE ON %s
    FOR EACH ROW EXECUTE FUNCTION %s();
`, strings.ToUpper(e.Name), unlink, table, one, other, unlink, ident(e.Plural), unlink)},
	}
}

// hasHistory reports whether any entity keeps one.
func hasHistory(m *model.Model) bool {
	for _, e := range m.Entities {
		if e.Logs() {
			return true
		}
	}
	return false
}

var historySource = replaceTildes(`
{{define "secret"}}package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// NewSecret makes a random value and returns only its hash.
// Nothing can send the value itself yet, so it is not kept.
func NewSecret() string {
	sum := sha256.Sum256([]byte(rand.Text()))
	return hex.EncodeToString(sum[:])
}
{{end}}

{{define "actor"}}package domain

import "context"

type actorKey struct{}

// WithActor says who is signed in, for the history.
func WithActor(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, actorKey{}, id)
}

// Actor returns who is signed in.
func Actor(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(actorKey{}).(int64)
	return id, ok
}
{{end}}

{{define "dal-connect"}}package dal

import (
	"context"
{{- if .History}}
	"strconv"

	"github.com/jackc/pgx/v5"
{{- end}}
	"github.com/jackc/pgx/v5/pgxpool"
{{- if .History}}

	"{{.Module}}/internal/domain"
{{- end}}
)
{{if .History}}
// Connect opens a pool that tells the database who is signed in.
// The database writes the history, so every query must carry this.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	config.PrepareConn = func(ctx context.Context, conn *pgx.Conn) (bool, error) {
		actor := ""
		if id, ok := domain.Actor(ctx); ok {
			actor = strconv.FormatInt(id, 10)
		}
		// Always set, so nobody inherits the last request's name.
		_, err := conn.Exec(ctx, "SELECT set_config('vof.actor', $1, false)", actor)
		return err == nil, err
	}
	return pgxpool.NewWithConfig(ctx, config)
}
{{- else}}
// Connect opens the pool the app and its tests use.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, url)
}
{{- end}}
{{end}}
`)
