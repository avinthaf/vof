package generate

import (
	"strings"
	"testing"

	"vof/internal/model"
	"vof/internal/parser"
)

func schema(t *testing.T, entity string) *Schema {
	t.Helper()
	f, err := parser.Parse("thing.entity.vf", entity)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.Build([]*parser.File{f})
	if err != nil {
		t.Fatal(err)
	}
	s, err := ReadSnapshot(Snapshot(SchemaOf(m)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigration(t *testing.T) {
	const old = "one entity.thing has name with at most 20 characters, size as enums \"a\", \"b\"\n" +
		"one entity.thing may have note\n"
	for _, c := range []struct{ name, new, sql, risk string }{
		{"nothing", old, "", ""},
		{"an optional field", old + "one entity.thing may have score as number", "ADD COLUMN score bigint;", ""},
		{"a longer limit", strings.Replace(old, "20", "30", 1), "ALTER COLUMN name TYPE varchar(30);", ""},
		{"one more value", strings.Replace(old, `"b"`, `"b", "c"`, 1), "CHECK (size IN ('a', 'b', 'c'));", ""},
		{"a shorter limit", strings.Replace(old, "20", "10", 1), "", "shorter limit"},
		{"a value gone", strings.Replace(old, `, "b"`, "", 1), "", "no longer allows 'b'"},
		{"a field gone", strings.Replace(old, "one entity.thing may have note\n", "", 1), "", "note is gone"},
		{"a new type", strings.Replace(old, "may have note", "may have note as number", 1), "", "changed type"},
		{"now required", strings.Replace(old, "may have note", "has note", 1), "", "now required"},
		{"now unique", strings.Replace(old, "has name", "has unique name", 1), "", "now unique"},
		{"new and required", old + "one entity.thing has score as number", "", "expand and contract"},
	} {
		sql, risks := Migration(schema(t, old), schema(t, c.new))
		up, _, _ := strings.Cut(sql, "-- +goose Down")
		var said []string
		for _, r := range risks {
			said = append(said, r.String())
		}
		all := strings.Join(said, "\n")
		switch {
		case c.risk != "" && (!strings.Contains(all, c.risk) || sql != ""):
			t.Errorf("%s: want the risk %q, got %q and %q", c.name, c.risk, all, sql)
		case c.risk == "" && (len(risks) > 0 || !strings.Contains(up, c.sql) || (c.sql == "") != (sql == "")):
			t.Errorf("%s: want %q, got %q and %q", c.name, c.sql, sql, all)
		}
	}
}
