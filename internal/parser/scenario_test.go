package parser

import (
	"strings"
	"testing"
)

func TestScenario(t *testing.T) {
	s, err := ParseScenario("create-team.scenario.kh", `check current entity.user has no entity.team
then create one entity.team
  with name=teamName
then add current entity.user to entity.team
otherwise fail with "Already in a team, sorry."`)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Checks[0].Absent || s.Creates[0].With[0] != (With{"name", "teamName"}) ||
		s.Adds[0].Target != "team" || s.Message != "Already in a team, sorry." {
		t.Errorf("got %+v", s)
	}

	const check = "check current entity.user has no entity.team\n"
	for src, want := range map[string]string{
		"":                                "empty",
		"when one entity.user is created": `expected "check", "create" or "add"`,
		"update one entity.user":          "not supported yet",
		"then create one entity.user":     `no "then"`,
		"create one entity.user\ncreate one entity.team":     `expected "then"`,
		"create one entity.user with":                        "expected a field name",
		"add current entity.user to entity.team":             "before it is introduced",
		check + "then create one entity.team":                `needs an "otherwise`,
		"create one entity.team\notherwise fail with \"no\"": `needs a "check"`,
		check + "otherwise fail with unquoted":               "quotes",
	} {
		_, err := ParseScenario("x.scenario.kh", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
}
