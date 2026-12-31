package generate

import (
	"strings"
	"testing"

	"vof/internal/model"
	"vof/internal/parser"
)

func schema(t *testing.T, entity string, more ...string) *Schema {
	t.Helper()
	f, err := parser.Parse("thing.entity.vf", entity)
	if err != nil {
		t.Fatal(err)
	}
	files := []*parser.File{f}
	for _, text := range more {
		box, err := parser.Parse("box.entity.vf", text)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, box)
	}
	m, _, err := model.Build(files)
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
		{"new and required", old + "one entity.thing has score as number", "", "populate entity.thing.score"},
	} {
		sql, risks, err := Migration(schema(t, old), schema(t, c.new), nil)
		if err != nil {
			t.Fatal(err)
		}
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

func TestRequiredLink(t *testing.T) {
	const box = "one entity.box has name"
	const thing = "one entity.thing has name\n"
	_, risks, err := Migration(schema(t, thing, box), schema(t, thing+"one entity.thing has one entity.box", box), nil)
	if err != nil || len(risks) != 1 || !strings.Contains(risks[0].String(), "expand and contract") {
		t.Error(err, risks)
	}
}

func TestParseChanges(t *testing.T) {
	got, err := ParseChanges("# note\nrename entity.a.b to c\n\nremove entity.a.d\n" +
		"populate entity.a.e with \"two words\"\npopulate entity.a.f with 3\npopulate entity.a.g with ?\n")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, a := range got {
		lines = append(lines, a.String())
	}
	want := "rename entity.a.b to c|remove entity.a.d|populate entity.a.e with \"two words\"|" +
		"populate entity.a.f with \"3\"|populate entity.a.g with ?"
	if strings.Join(lines, "|") != want {
		t.Error(lines)
	}
	if _, err := ParseChanges("delete everything"); err == nil {
		t.Error("an unknown line was accepted")
	}
}
