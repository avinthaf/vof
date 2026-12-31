package generate

import (
	"fmt"
	"regexp"
	"strings"

	"vof/internal/model"
)

var unsafeName = regexp.MustCompile(`[^a-z0-9]+`)

// keepName names the function, the trigger and the refusal of a rule.
func keepName(k *model.Keep) string {
	name := fmt.Sprintf("%s_keeps_%s_%s", snake(k.Member.Plural), snake(k.Link.Name),
		unsafeName.ReplaceAllString(strings.ToLower(k.Value), "_"))
	return name[:min(len(name), 63)]
}

// triggers enforce rules in the database, so no request can get around them.
func triggers(m *model.Model) []Trigger {
	var out []Trigger
	for _, k := range m.Keeps {
		name, table, groups := keepName(k), ident(k.Member.Plural), ident(k.Group.Plural)
		link, column, value := snake(k.Link.Name)+"_id", ident(k.Field.Name), quoteSQL(k.Value)
		// Locking the group makes two such changes take turns.
		out = append(out, Trigger{Name: name, SQL: fmt.Sprintf(`-- %s ENTITY %s
-- +goose StatementBegin
CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.%s IS NULL OR OLD.%s::text IS DISTINCT FROM %s THEN
        RETURN NULL;
    END IF;
    PERFORM 1 FROM %s WHERE id = OLD.%s FOR NO KEY UPDATE;
    IF FOUND AND NOT EXISTS (SELECT 1 FROM %s WHERE %s = OLD.%s AND %s::text = %s) THEN
        RAISE EXCEPTION %s USING ERRCODE = 'check_violation', CONSTRAINT = '%s';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER %s AFTER UPDATE OR DELETE ON %s
    FOR EACH ROW EXECUTE FUNCTION %s();
`, strings.ToUpper(k.Group.Name), k.Name, name, link, column, value, groups, link,
			table, link, link, column, value, quoteSQL(strings.ReplaceAll(k.Message, "%", "%%")), name,
			name, table, name)})
	}
	return out
}

// keepData is how the database layer words a refusal.
type keepData struct{ Name, Message string }
