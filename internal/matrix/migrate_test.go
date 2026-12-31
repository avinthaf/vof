//go:build matrix

package matrix

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"strings"
	"testing"

	"vof/internal/generate"
	"vof/internal/model"
	"vof/internal/parser"
)

// psql runs SQL in one database of the test container.
func psql(t *testing.T, database, sql string) string {
	t.Helper()
	cmd := exec.Command("docker", "exec", "-i", os.Getenv("MATRIX_CONTAINER"),
		"psql", "-U", "postgres", "-d", database, "-v", "ON_ERROR_STOP=1", "-qtA", "-1")
	cmd.Stdin = strings.NewReader(sql)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s\n%s\n%s", database, out.String(), sql)
	}
	return out.String()
}

func createdb(t *testing.T, name string) string {
	t.Helper()
	create := exec.Command("docker", "exec", os.Getenv("MATRIX_CONTAINER"), "createdb", "-U", "postgres", name)
	if out, err := create.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return name
}

// shape lists what a database holds. Column order is left out.
const shape = `
SELECT 'column', table_name, column_name, data_type, character_maximum_length, is_nullable, column_default, is_identity
FROM information_schema.columns WHERE table_schema = 'public' ORDER BY 2, 3;
SELECT 'constraint', conrelid::regclass, conname, pg_get_constraintdef(oid)
FROM pg_constraint WHERE connamespace = 'public'::regnamespace AND contype <> 'n' ORDER BY 2::text, 3;
SELECT 'index', indexdef FROM pg_indexes WHERE schemaname = 'public' ORDER BY 2;`

func schemaOf(t *testing.T, spec map[string]string) *generate.Schema {
	t.Helper()
	var entities []*parser.File
	var scenarios []*parser.Scenario
	for name, text := range spec {
		if strings.HasSuffix(name, ".entity.vf") {
			f, err := parser.Parse(name, text)
			if err != nil {
				t.Fatal(err)
			}
			entities = append(entities, f)
		} else {
			s, err := parser.ParseScenario(name, text)
			if err != nil {
				t.Fatal(err)
			}
			scenarios = append(scenarios, s)
		}
	}
	m, _, err := model.Build(entities)
	if err == nil {
		err = m.AddScenarios(scenarios)
	}
	if err != nil {
		t.Fatal(err)
	}
	return generate.SchemaOf(m)
}

// up is the part of a migration that moves forward.
func up(sql string) string {
	before, _, _ := strings.Cut(sql, "-- +goose Down")
	return before
}

func down(sql string) string {
	_, after, _ := strings.Cut(sql, "-- +goose Down")
	return after
}

// Each version changes the one before it in ways voc can write.
var versions = []map[string]string{
	{
		"team.entity.vf": "one entity.team has name\n",
		"user.entity.vf": "one entity.user has unique email as email, unique name with at most 40 characters\none entity.user may have one entity.team\n" +
			"one entity.user authenticates with email and password\n",
		"item.entity.vf": "one entity.item has title with at least 3 and at most 20 characters, size as enums \"a\", \"b\" with default \"a\"\n" +
			"one entity.item has one entity.team\none entity.item may have score as number\n",
		"create-item.scenario.vf": "create one entity.item\n",
	},
	{
		// Longer and looser values, a new default, and new optional things.
		"team.entity.vf": "one entity.team has name\n",
		"user.entity.vf": "one entity.user has unique email as email, name with at most 40 characters\none entity.user may have one entity.team\n" +
			"one entity.user authenticates with email and password\n",
		"item.entity.vf": "one entity.item has title with at least 1 and at most 200 characters, size as enums \"a\", \"b\", \"c\" with default \"c\"\n" +
			"one entity.item may have one entity.team on delete clear\none entity.item may have score as number\n" +
			"one entity.item may have unique code with at most 9 characters, seen-at as datetime with default now\n" +
			"log entity.item updates in title\n",
		"create-item.scenario.vf": "create one entity.item\n",
		"update-item.scenario.vf": "update entity.item with title\n",
	},
	{
		// New tables, a required field with a default, rules and a when file.
		"team.entity.vf": "one entity.team has name\n",
		"user.entity.vf": "one entity.user has unique email as email, name with at most 40 characters\none entity.user may have one entity.team\n" +
			"one entity.user authenticates with email and password\none entity.user may have many entity.boards\n",
		"board.entity.vf": "one entity.board has name, one entity.team\none entity.board may have many entity.users\n" +
			"    with role as enums \"admin\", \"member\" with default \"member\"\n",
		"item.entity.vf": "one entity.item has title with at most 200 characters, size as enums \"a\", \"b\", \"c\"\n" +
			"one entity.item may have one entity.team on delete remove\none entity.item may have score as number\n" +
			"one entity.item may have unique code with at most 9 characters, seen-at as datetime\n" +
			"one entity.item may have one entity.board\none entity.item may have one entity.user with fieldname helper\n" +
			"one entity.item may have seen-on as date\n" +
			"check helper has role in the entity.board\notherwise fail with \"No.\"\n" +
			"log entity.item creation\nlog entity.item updates in title\n",
		"note.entity.vf":          "one entity.note has text\none entity.note may have one entity.item on delete remove\n",
		"create-item.scenario.vf": "create one entity.item\n",
		"create-note.scenario.vf": "create one entity.note\n",
		"update-item.scenario.vf": "update entity.item with title\n",
		"note-item.scenario.vf":   "when entity.item.score is set\nthen create entity.note with\n    text = \"new\"\n",
		"view-items.scenario.vf":  "get entity.items for current entity.team\n    order by entity.item.title ascending\n",
	},
}

func TestMigrate(t *testing.T) {
	if os.Getenv("MATRIX_CONTAINER") == "" {
		t.Fatal("set MATRIX_CONTAINER")
	}
	var schemas []*generate.Schema
	var fresh []string
	for i, v := range versions {
		s := schemaOf(t, maps.Clone(v))
		db := createdb(t, fmt.Sprintf("fresh%d", i))
		sql, risks, err := generate.Migration(&generate.Schema{}, s, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(risks) > 0 {
			t.Fatal(risks)
		}
		psql(t, db, up(sql))
		schemas = append(schemas, s)
		fresh = append(fresh, psql(t, db, shape))
	}

	db := createdb(t, "migrated")
	first, _, _ := generate.Migration(&generate.Schema{}, schemas[0], nil)
	psql(t, db, up(first))
	// Rows already there must survive every step.
	psql(t, db, "INSERT INTO teams (name) VALUES ('t'); INSERT INTO items (title, team_id) VALUES ('old', 1), ('older', 1);")

	var steps []string
	for i := 1; i < len(schemas); i++ {
		sql, risks, err := generate.Migration(schemas[i-1], schemas[i], nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(risks) > 0 {
			t.Fatalf("version %d: %v", i+1, risks)
		}
		steps = append(steps, sql)
		psql(t, db, up(sql))
		if got := psql(t, db, shape); got != fresh[i] {
			t.Errorf("version %d: migrated differs from fresh\n%s\n--- migrated\n%s\n--- fresh\n%s", i+1, sql, got, fresh[i])
		}
	}
	if got := psql(t, db, "SELECT count(*) FROM items"); strings.TrimSpace(got) != "2" {
		t.Errorf("rows lost: %s", got)
	}
	// Going down again must restore each version.
	for i := len(steps) - 1; i >= 0; i-- {
		psql(t, db, down(steps[i]))
		if got := psql(t, db, shape); got != fresh[i] {
			t.Errorf("down to version %d differs\n%s\n--- migrated\n%s\n--- fresh\n%s", i+1, down(steps[i]), got, fresh[i])
		}
	}
}

// Answers keep the data while names and requirements change.
func TestMigrateAnswers(t *testing.T) {
	if os.Getenv("MATRIX_CONTAINER") == "" {
		t.Fatal("set MATRIX_CONTAINER")
	}
	before := map[string]string{
		"team.entity.vf": "one entity.team has name\n",
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n" +
			"one entity.user may have one entity.team\n",
		"item.entity.vf": "one entity.item has unique title with at most 20 characters, size as enums \"a\", \"b\", one entity.team\n" +
			"one entity.item may have one entity.user with fieldname helper\none entity.item may have priority as enums \"low\", \"high\"\n" +
			"one entity.item may have estimate as number\n" +
			"check helper belongs to the entity.team\notherwise fail with \"No.\"\n",
		"create-item.scenario.vf": "create one entity.item\n",
		"view-items.scenario.vf":  "get entity.items for current entity.team\n    order by entity.item.title ascending\n",
	}
	after := maps.Clone(before)
	after["item.entity.vf"] = "one entity.item has unique name with at most 20 characters, shape as enums \"a\", \"b\", one entity.team\n" +
		"one entity.item may have one entity.user with fieldname owner\none entity.item has priority as enums \"low\", \"high\"\n" +
		"one entity.item has count as number\n" +
		"check owner belongs to the entity.team\notherwise fail with \"No.\"\n"
	after["view-items.scenario.vf"] = "get entity.items for current entity.team\n    order by entity.item.name ascending\n"
	answers, err := generate.ParseChanges("rename entity.item.title to name\nrename entity.item.size to shape\n" +
		"rename entity.item.helper to owner\nremove entity.item.estimate\n" +
		"populate entity.item.priority with \"low\"\npopulate entity.item.count with 7\n")
	if err != nil {
		t.Fatal(err)
	}

	migration := func(from, to *generate.Schema, answers []generate.Answer) string {
		sql, risks, err := generate.Migration(from, to, answers)
		if err != nil || len(risks) > 0 {
			t.Fatal(err, risks)
		}
		return sql
	}
	old, new := schemaOf(t, before), schemaOf(t, after)
	shapes := map[string]string{}
	for name, s := range map[string]*generate.Schema{"old_answers": old, "new_answers": new} {
		database := createdb(t, name)
		psql(t, database, up(migration(&generate.Schema{}, s, nil)))
		shapes[name] = psql(t, database, shape)
	}

	db := createdb(t, "answered")
	psql(t, db, up(migration(&generate.Schema{}, old, nil)))
	psql(t, db, "INSERT INTO teams (name) VALUES ('t'); INSERT INTO items (title, size, team_id) VALUES ('kept', 'b', 1);")
	sql := migration(old, new, answers)
	psql(t, db, up(sql))
	if got := psql(t, db, shape); got != shapes["new_answers"] {
		t.Errorf("migrated differs from fresh\n%s\n--- migrated\n%s\n--- fresh\n%s", sql, got, shapes["new_answers"])
	}
	if got := strings.TrimSpace(psql(t, db, "SELECT name, shape, priority, count FROM items")); got != "kept|b|low|7" {
		t.Errorf("data is %q", got)
	}
	psql(t, db, down(sql))
	// The removed column comes back, and both its copies are optional.
	if got := psql(t, db, shape); got != shapes["old_answers"] {
		t.Errorf("down differs\n%s\n--- migrated\n%s\n--- old\n%s", down(sql), got, shapes["old_answers"])
	}
}

// A required link can be filled with one new record for each group.
func TestMigrateEach(t *testing.T) {
	if os.Getenv("MATRIX_CONTAINER") == "" {
		t.Fatal("set MATRIX_CONTAINER")
	}
	before := map[string]string{
		"team.entity.vf": "one entity.team has name\n",
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n" +
			"one entity.user may have one entity.team\n",
		"task.entity.vf": "one entity.task has title, one entity.team\n",
	}
	after := maps.Clone(before)
	after["user.entity.vf"] += "one entity.user may have many entity.boards\n"
	after["board.entity.vf"] = "one entity.board has title, one entity.team\none entity.board may have many entity.users\n" +
		"    with role as enums \"admin\", \"member\" with default \"member\"\n"
	after["task.entity.vf"] = "one entity.task has title, one entity.board\n"
	answers, err := generate.ParseChanges("populate entity.task.board with one entity.board per entity.team with\n" +
		"    title = \"General\",\n    team = entity.task.team\n" +
		"then link entity.board to every entity.user in entity.team with role \"admin\"\n\nremove entity.task.team\n")
	if err != nil {
		t.Fatal(err)
	}
	old, new := schemaOf(t, before), schemaOf(t, after)
	sql, risks, err := generate.Migration(old, new, answers)
	if err != nil || len(risks) > 0 {
		t.Fatal(err, risks)
	}

	start := func(name string, s *generate.Schema) string {
		db := createdb(t, name)
		first, _, _ := generate.Migration(&generate.Schema{}, s, nil)
		psql(t, db, up(first))
		return db
	}
	fresh := psql(t, start("new_each", new), shape)
	db := start("each", old)
	psql(t, db, "INSERT INTO teams (name) VALUES ('a'), ('b'), ('empty');"+
		"INSERT INTO users (email, password_hash, team_id) VALUES ('1@x', 'h', 1), ('2@x', 'h', 1), ('3@x', 'h', 2), ('4@x', 'h', NULL);"+
		"INSERT INTO tasks (title, team_id) VALUES ('one', 1), ('two', 2), ('three', 1);")
	was := psql(t, db, shape)
	psql(t, db, up(sql))
	if got := psql(t, db, shape); got != fresh {
		t.Errorf("migrated differs from fresh\n%s\n--- migrated\n%s\n--- fresh\n%s", sql, got, fresh)
	}
	// Each task is on its own team's board, and only that team joined.
	for query, want := range map[string]string{
		"SELECT count(*) FROM boards": "3",
		"SELECT string_agg(k.title || ':' || b.team_id, ',' ORDER BY k.id) FROM tasks k JOIN boards b ON b.id = k.board_id": "one:1,two:2,three:1",
		"SELECT string_agg(m.user_id || ':' || b.team_id || ':' || m.role, ',' ORDER BY m.user_id) " +
			"FROM boards_users m JOIN boards b ON b.id = m.board_id": "1:1:admin,2:1:admin,3:2:admin",
	} {
		if got := strings.TrimSpace(psql(t, db, query)); got != want {
			t.Errorf("%s: got %s, want %s", query, got, want)
		}
	}
	// The next board made by the app must not collide.
	if got := psql(t, db, "INSERT INTO boards (title, team_id) VALUES ('next', 1) RETURNING id"); strings.TrimSpace(got) != "4" {
		t.Errorf("the next board got %s", got)
	}
	psql(t, db, down(sql))
	// The team link comes back empty, so it cannot be required.
	want := strings.Replace(was, "column|tasks|team_id|bigint||NO|", "column|tasks|team_id|bigint||YES|", 1)
	if got := psql(t, db, shape); got != want {
		t.Errorf("down differs\n%s\n--- migrated\n%s\n--- old\n%s", down(sql), got, want)
	}
}
