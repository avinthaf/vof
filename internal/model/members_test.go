package model

import (
	"strings"
	"testing"

	"vof/internal/parser"
)

func TestMembershipWording(t *testing.T) {
	files := map[string]string{
		"user":  "one entity.user has unique email as email\none entity.user authenticates with email and password\none entity.user may have many entity.boards",
		"board": "one entity.board has title\none entity.board may have many entity.users\n    with role as enums \"admin\", \"member\"",
	}
	for scenario, want := range map[string]string{
		"create one entity.board\nthen link entity.board to current entity.user with role \"admin\"":                                                                                   "",
		"create one entity.board\nthen link entity.board to current entity.user":                                                                                                       `add "with role"`,
		"create one entity.board\nthen link entity.board to current entity.user with role \"boss\"":                                                                                    "not one of the values",
		"check current entity.user has role \"admin\" in entity.board\n    or no entity.user has role \"admin\" in entity.board\ncreate one entity.board\notherwise fail with \"No.\"": "list one link",
		"check current entity.user has age in entity.board\ncreate one entity.board\notherwise fail with \"No.\"":                                                                      `has no "age"`,
	} {
		m, _, err := build(t, files)
		if err != nil {
			t.Fatal(err)
		}
		s, err := parser.ParseScenario("create-board.scenario.vf", scenario)
		if err != nil {
			t.Fatal(err)
		}
		err = m.AddScenarios([]*parser.Scenario{s})
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", scenario, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: got %v, want %q", scenario, err, want)
		}
	}
}
