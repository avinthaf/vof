package model

import (
	"reflect"
	"strings"
	"testing"

	"vof/internal/parser"
)

// build parses the sources, keyed by entity name, and builds the model.
func build(t *testing.T, sources map[string]string) (*Model, []string, error) {
	t.Helper()
	var files []*parser.File
	for name, src := range sources {
		f, err := parser.Parse(name+".entity.vf", src)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return Build(files)
}

func TestOneToMany(t *testing.T) {
	m, warnings, err := build(t, map[string]string{
		"user":         "one entity.user has unique email as email\none entity.user may have one entity.organization",
		"organization": "one entity.organization has many entity.users",
	})
	if err != nil || len(warnings) != 0 {
		t.Fatal(err, warnings)
	}
	user := m.Entities[1]
	want := Reference{Name: "organization", Target: "organization", Optional: true, OnDelete: "block", AtLeastOne: true, Line: 2}
	if user.Name != "user" || len(user.References) != 1 || user.References[0] != want {
		t.Errorf("got %+v", user)
	}
	if *user.Fields[0].AtMost != 254 {
		t.Errorf("email limit: got %d", *user.Fields[0].AtMost)
	}
}

func TestManySideOnlyWarns(t *testing.T) {
	m, warnings, err := build(t, map[string]string{
		"company":  "one entity.company has many entity.categories",
		"category": "one entity.category has name",
	})
	if err != nil || len(warnings) != 1 || !m.Entities[0].References[0].Optional {
		t.Fatal(m, warnings, err)
	}
}

func TestManyToManyAndDeleteRule(t *testing.T) {
	m, _, err := build(t, map[string]string{
		"user": "one entity.user has many entity.teams",
		"team": "one entity.team has many entity.users",
	})
	if err != nil || len(m.ManyToMany) != 1 || !reflect.DeepEqual(m.ManyToMany[0], ManyToMany{A: "team", B: "user", NeedA: true, NeedB: true}) {
		t.Fatal(m, err)
	}
}

func TestDeleteRuleChangesReference(t *testing.T) {
	m, _, err := build(t, map[string]string{
		"post": "one entity.post has one entity.user on delete remove",
		"user": "one entity.user has name",
	})
	if err != nil || m.Entities[0].References[0].OnDelete != "delete" {
		t.Fatal(m, err)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ user, team, want string }{
		{"one entity.user may have one entity.ghost", "", "add ghost.entity.vf"},
		{"one entity.user has many entity.team", "", "write entity.teams here"},
		{"one entity.user has name, name", "", "stated twice"},
		{"one entity.user has unique name", "", `needs an "at most" limit`},
		{"one entity.user has one entity.user", "", `must say "may have"`},
		{"one entity.user has one entity.team\none entity.user has one entity.team", "", "already stated"},
		{"one entity.user has one entity.team\none entity.user has many entity.teams", "", "contradicts"},
		{"one entity.user has one entity.team", "one entity.team has one entity.user", "one-to-one"},
		{"one entity.user has team\none entity.user has one entity.team", "", "is used twice"},
		{"one entity.user has one entity.team on delete clear", "one entity.team has name", "on delete clear"},
	}
	for _, c := range cases {
		_, _, err := build(t, map[string]string{"user": c.user, "team": c.team})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q + %q: got %v, want %q", c.user, c.team, err, c.want)
		}
	}
}

func TestPlural(t *testing.T) {
	for in, want := range map[string]string{
		"user": "users", "category": "categories", "day": "days",
		"address": "addresses", "sales-person": "sales-people",
		"criterion": "criteria", "cactus": "cacti",
	} {
		if got := Plural(in); got != want {
			t.Errorf("Plural(%q) = %q, want %q", in, got, want)
		}
	}
}

// scenarios builds a small task board, then adds one scenario.
func scenarios(t *testing.T, many, src string) (*Model, error) {
	t.Helper()
	m, _, err := build(t, map[string]string{
		"user": "one entity.user has unique email as email\n" +
			"one entity.user may have one entity.team\n" +
			"one entity.user authenticates with email and password",
		"team": "one entity.team has name\none entity.team " + many + " many entity.users",
		"task": "one entity.task has title, one entity.user with fieldname reporter\n" +
			"  one entity.team\n" +
			"one entity.task may have note, one entity.user with fieldname assignee",
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := parser.ParseScenario("x.scenario.vf", src)
	if err != nil {
		t.Fatal(err)
	}
	return m, m.AddScenarios([]*parser.Scenario{s})
}

func TestHasMany(t *testing.T) {
	alone := "create one entity.team"
	if _, err := scenarios(t, "may have", alone); err != nil {
		t.Error(err)
	}
	if _, err := scenarios(t, "has", alone); err == nil || !strings.Contains(err.Error(), "also link one") {
		t.Errorf("got %v", err)
	}
}

func TestLinksAndInputs(t *testing.T) {
	m, err := scenarios(t, "has", `check current entity.user has one entity.team
check assignee belongs to current entity.team
create one entity.task with title, note, assignee?
then link entity.task to current entity.user via entity.task.reporter
then link entity.task to current entity.team
otherwise fail with "Join a team"
otherwise fail with "Not in {current entity.team.name}"`)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Creates[0]
	// "note" is optional, but listed without "?", so it must be sent.
	if c.Fields[1].Name != "note" || c.Fields[1].Skippable || !c.References[0].Skippable {
		t.Errorf("inputs: got %+v %+v", c.Fields, c.References)
	}
	if len(c.Own) != 2 || c.Own[0].Through != nil || c.Own[1].Through.Name != "team" || len(c.Checks) != 2 {
		t.Errorf("got %+v", c)
	}
}

func TestDefaultMustBeListed(t *testing.T) {
	_, _, err := build(t, map[string]string{"task": `one entity.task has status as enums "a" with default "b"`})
	if err == nil || !strings.Contains(err.Error(), "not one of the values") {
		t.Errorf("got %v", err)
	}
}

func TestScenarioErrors(t *testing.T) {
	const reporter = "then link entity.task to current entity.user via entity.task.reporter\n"
	const team = "then link entity.task to current entity.team\n"
	for src, want := range map[string]string{
		"create one entity.user with email":                                               `"password" is missing`,
		"create one entity.user with email=password, password":                            "twice",
		"create one entity.user with email, password, age":                                `has no "age"`,
		"create one entity.user with email?, password":                                    `cannot have "?"`,
		"create one entity.team\nthen link current entity.user to entity.team":            "moving is not decided",
		"create one entity.task with title\n" + reporter:                                  `required link "team"`,
		"create one entity.task with title\n" + reporter + team:                           "may have none",
		"create one entity.task with title\nthen link entity.task to current entity.user": "pick one with",
		"create one entity.task with title, reporter\n" + reporter:                        `set by "link"`,
	} {
		_, err := scenarios(t, "has", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestDelete(t *testing.T) {
	const check = "check entity.task belongs to current entity.user via entity.task.reporter\n"
	m, err := scenarios(t, "has", check+"delete entity.task\notherwise fail with \"no\"")
	if err != nil || len(m.Warnings) != 0 || !m.Deletes[0].Checks[0].Self {
		t.Fatal(m, err)
	}
	m, err = scenarios(t, "may have", "delete one entity.task")
	if err != nil || len(m.Warnings) != 1 {
		t.Fatal(m, err)
	}
	for src, want := range map[string]string{
		"delete entity.user": "with none",
		"check entity.task belongs to current entity.user\ndelete entity.task\notherwise fail with \"no\"": "pick one",
		check + "create one entity.team\notherwise fail with \"no\"":                                       "only works when updating",
	} {
		if _, err := scenarios(t, "has", src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestRule(t *testing.T) {
	sources := map[string]string{
		"team": "one entity.team has name",
		"user": "one entity.user may have one entity.team",
		"task": "one entity.task has one entity.team\none entity.task may have one entity.user with fieldname assignee\n" +
			"check assignee belongs to the entity.team\notherwise fail with \"no\"",
	}
	m, _, err := build(t, sources)
	if err != nil || m.Entities[0].Rules[0].Theirs.Target != "team" {
		t.Fatal(err)
	}
	sources["user"] = "one entity.user has name"
	if _, _, err := build(t, sources); err == nil || !strings.Contains(err.Error(), "TASK ENTITY RULE-001") {
		t.Error(err)
	}
}

func TestUpdate(t *testing.T) {
	block := func(label, link, with string) string {
		return "(" + label + ")\ncheck entity.task belongs to current entity.user via entity.task." + link +
			"\nupdate entity.task" + with + "\notherwise fail with \"no\"\n"
	}
	m, err := scenarios(t, "may have", block("A", "reporter", "")+block("B", "assignee", " with title, note"))
	if err != nil {
		t.Fatal(err)
	}
	u := m.Updates[0]
	if len(u.Grants) != 2 || !u.Sends("team") || len(u.Grants[1].Names) != 2 {
		t.Errorf("got %+v", u.Grants)
	}
	if _, err := scenarios(t, "has", block("A", "reporter", " with colour")); err == nil {
		t.Error("an unknown name was accepted")
	}
}

func TestWhen(t *testing.T) {
	const head = "when entity.task.assignee is set\n"
	m, err := scenarios(t, "may have", head+"then create entity.team with name = \"{entity.task.title}\"")
	if err != nil || len(m.Reactions) != 1 || len(m.Warnings) != 1 {
		t.Fatal(m, err)
	}
	for src, want := range map[string]string{
		"then create entity.team with name = \"{entity.task.nope}\"":     "no field or link",
		"then create entity.team with name = \"{entity.task.assignee}\"": "whole record",
		"then create entity.team with size = \"1\"":                      "no field or link",
	} {
		if _, err := scenarios(t, "may have", head+src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestList(t *testing.T) {
	m, err := scenarios(t, "may have", "get entity.tasks for current entity.user via entity.task.assignee\n  limit to page-size at most 5")
	if err != nil || m.Lists[0].Default != 5 || !m.Lists[0].Descending || m.Lists[0].Through != nil {
		t.Fatal(m, err)
	}
	for src, want := range map[string]string{
		"get entity.tasks for current entity.user":                                        "pick one",
		"get entity.tasks for current entity.team\n  order by entity.task.note ascending": "optional field",
	} {
		if _, err := scenarios(t, "may have", src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}

func TestLog(t *testing.T) {
	m, err := scenarios(t, "may have", "delete entity.task")
	if err != nil || len(m.Lists) != 0 {
		t.Fatal(err)
	}
	parse := func(name, src string) *parser.File {
		f, err := parser.Parse(name, src)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	user := parse("user.entity.vf", "one entity.user has name, unique email as email\none entity.user authenticates with email and password")
	note := parse("note.entity.vf", "one entity.note has title, one entity.user on delete remove\nlog entity.note creation\nlog entity.note updates in\n  title, user\nlog entity.note deletion")
	m, _, err = Build([]*parser.File{user, note})
	if err != nil || len(m.entity("note").Log) != 2 || !m.entity("note").LogCreation {
		t.Fatal(m, err)
	}
	s, err := parser.ParseScenario("delete-user.scenario.vf", "delete entity.user")
	if err != nil {
		t.Fatal(err)
	}
	// The database logs it, however the record goes.
	if err := m.AddScenarios([]*parser.Scenario{s}); err != nil {
		t.Error("a cascade into a logged entity: got", err)
	}

	hand := parse("note-log.entity.vf", "one entity.note-log has title")
	for want, files := range map[string][]*parser.File{
		"delete note-log.entity.vf": {user, note, hand},
		"must authenticate":         {parse("note.entity.vf", "one entity.note has title\nlog entity.note updates in title")},
		"no field or link":          {user, parse("note.entity.vf", "one entity.note has title\nlog entity.note updates in colour")},
		"add one":                   {user, parse("note.entity.vf", "one entity.note has title\nlog entity.note creation")},
	} {
		if _, _, err := Build(files); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}
