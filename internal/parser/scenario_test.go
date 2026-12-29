package parser

import (
	"strings"
	"testing"
)

func TestScenario(t *testing.T) {
	s, err := ParseScenario("create-task.scenario.kh", `check(A) current entity.user has one entity.team
check (B) assignee belongs to current entity.team
create one entity.task with
    title,
    description?,
    status?
    assignee=who?
then link entity.task to current entity.user via entity.task.reporter
  then link current entity.team to the entity.task
otherwise(B) fail with "Not in {current entity.team.name}"
otherwise(A) fail with "Join a team, first"`)
	if err != nil {
		t.Fatal(err)
	}
	with := s.Creates[0].With
	if len(with) != 4 || with[0].Skippable || !with[2].Skippable ||
		with[3] != (With{Item: "assignee", Key: "who", Skippable: true}) {
		t.Errorf("with: got %+v", with)
	}
	if len(s.Links) != 2 || s.Links[0].Via != "reporter" || !s.Links[1].Left.Current {
		t.Errorf("links: got %+v", s.Links)
	}
	c := s.Checks
	if c[0].Message != "Join a team, first" || c[1].Link != "assignee" || !strings.HasPrefix(c[1].Message, "Not in") {
		t.Errorf("checks: got %+v", c)
	}
}

func TestUnnamedChecksPairInOrder(t *testing.T) {
	s, err := ParseScenario("x.scenario.kh", `check current entity.user has no entity.team
check current entity.user has one entity.club
create one entity.team
otherwise fail with "first"
otherwise fail with "second"`)
	if err != nil || s.Checks[0].Message != "first" || s.Checks[1].Message != "second" {
		t.Fatal(s, err)
	}
}

func TestScenarioErrors(t *testing.T) {
	const check = "check current entity.user has no entity.team\n"
	const named = "check(A) current entity.user has no entity.team\ncreate one entity.team\n"
	for src, want := range map[string]string{
		"":                                 "empty",
		"when one entity.user is created":  "expected entity.<name>.<field>",
		"when entity.task.assignee is set": `needs a "then create" line`,
		"update one entity.user with":      "expected a field or link name",
		"delete entity.task via x":         "unexpected words",
		"then create one entity.user":      `no "then"`,
		"create one entity.user\ncreate one entity.team":               `expected "then"`,
		"create one entity.user with":                                  "expected a field name",
		"add current entity.user to entity.team":                       `write "link"`,
		"link current entity.user to entity.team":                      "before it is introduced",
		check + "create one entity.team":                               `needs an "otherwise`,
		"create one entity.team\notherwise fail with \"no\"":           `has no "check"`,
		check + "create one entity.team\notherwise fail with unquoted": "quotes",
		named + "otherwise fail with \"no\"":                           "name every",
		named + "otherwise(B) fail with \"no\"":                        `needs an "otherwise`,
	} {
		_, err := ParseScenario("x.scenario.kh", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}
