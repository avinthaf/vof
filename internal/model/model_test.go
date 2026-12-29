package model

import (
	"strings"
	"testing"

	"kahn/internal/parser"
)

// build parses the sources, keyed by entity name, and builds the model.
func build(t *testing.T, sources map[string]string) (*Model, []string, error) {
	t.Helper()
	var files []*parser.File
	for name, src := range sources {
		f, err := parser.Parse(name+".entity.kh", src)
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
	want := Reference{Target: "organization", Optional: true, OnDelete: "block", AtLeastOne: true}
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
		"team": "one entity.team has many entity.users\ndeleting one entity.team unlinks its entity.users",
	})
	if err != nil || len(m.ManyToMany) != 1 || m.ManyToMany[0] != (ManyToMany{A: "team", B: "user", NeedA: true, NeedB: true}) {
		t.Fatal(m, err)
	}
}

func TestDeleteRuleChangesReference(t *testing.T) {
	m, _, err := build(t, map[string]string{
		"post": "one entity.post has one entity.user",
		"user": "deleting one entity.user deletes its entity.posts",
	})
	if err != nil || m.Entities[0].References[0].OnDelete != "delete" {
		t.Fatal(m, err)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ user, team, want string }{
		{"one entity.user may have one entity.ghost", "", "add ghost.entity.kh"},
		{"one entity.user has many entity.team", "", "write entity.teams here"},
		{"one entity.user has name, name", "", "stated twice"},
		{"one entity.user has unique name", "", `needs an "at most" limit`},
		{"one entity.user has one entity.user", "", "relate to itself"},
		{"one entity.user has one entity.team\none entity.user has one entity.team", "", "already stated"},
		{"one entity.user has one entity.team\none entity.user has many entity.teams", "", "contradicts"},
		{"one entity.user has one entity.team", "one entity.team has one entity.user", "one-to-one"},
		{"one entity.user has team\none entity.user has one entity.team", "", "clashes"},
		{"one entity.user has one entity.team", "deleting one entity.team unlinks its entity.users", `cannot use "unlinks"`},
		{"", "deleting one entity.team deletes its entity.users", "point to it"},
		{"one entity.user has many entity.teams", "one entity.team has many entity.users\ndeleting one entity.team deletes its entity.users", "only removes links"},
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

// scenarios builds the users and teams model, then adds one scenario.
func scenarios(t *testing.T, many, src string) error {
	t.Helper()
	m, _, err := build(t, map[string]string{
		"user": "one entity.user has unique email as email\n" +
			"one entity.user may have one entity.team\n" +
			"one entity.user authenticates with email and password",
		"team": "one entity.team has name\none entity.team " + many + " many entity.users",
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := parser.ParseScenario("x.scenario.kh", src)
	if err != nil {
		t.Fatal(err)
	}
	return m.AddScenarios([]*parser.Scenario{s})
}

func TestHasMany(t *testing.T) {
	alone := "create one entity.team"
	if err := scenarios(t, "may have", alone); err != nil {
		t.Error(err)
	}
	if err := scenarios(t, "has", alone); err == nil || !strings.Contains(err.Error(), "also add one") {
		t.Errorf("got %v", err)
	}
}

func TestScenarioErrors(t *testing.T) {
	const add = "then create one entity.team\nthen add current entity.user to entity.team\n"
	for src, want := range map[string]string{
		"create one entity.user with email":                                                 `"password" is missing`,
		"create one entity.user with email=password, password":                              "twice",
		"create one entity.user with email, password, age":                                  `has no "age"`,
		"create one entity.team\nthen add current entity.user to entity.team":               "moving is not decided",
		"check current entity.team has no entity.user\n" + add + `otherwise fail with "no"`: "must authenticate",
	} {
		err := scenarios(t, "has", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}
