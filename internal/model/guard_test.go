package model

import (
	"strings"
	"testing"

	"vof/internal/parser"
)

const cards = "one entity.card has name, one entity.box\n" +
	"one entity.card may have one entity.card with fieldname parent\n" +
	"one entity.card may have many entity.cards\n" +
	"    with relation as enums \"blocks\", \"pairs\"(both ways)\n"

func TestSelfLinks(t *testing.T) {
	m, _, err := build(t, map[string]string{
		"box": "one entity.box has name",
		"card": cards + "(RULE-001)\ncheck parent never loops\notherwise fail with \"a\"\n" +
			"(RULE-002)\ncheck relation \"blocks\" never loops\notherwise fail with \"b\"\n" +
			"(RULE-003)\ncheck linked entity.card has the same entity.box\notherwise fail with \"c\"\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Selves) != 1 || len(m.ManyToMany) != 0 || len(m.Guards) != 3 {
		t.Fatalf("got %d self pairs, %d other pairs, %d rules", len(m.Selves), len(m.ManyToMany), len(m.Guards))
	}
}

func TestSelfLinkErrors(t *testing.T) {
	rule := func(check string) string { return cards + check + "\notherwise fail with \"no\"\n" }
	cases := []struct{ card, want string }{
		{"one entity.card has name, one entity.box\none entity.card has many entity.cards", `must say "may have"`},
		{rule("check box never loops"), "is not a link from entity.card to itself"},
		{rule("check relation never loops"), "say which value cannot loop"},
		{rule(`check relation "pairs" never loops`), "always loops"},
		{rule(`check relation "nope" never loops`), "not one of the values"},
		{rule("check linked entity.box has the same entity.box"), `only "linked entity.card"`},
		{rule("check linked entity.card has the same entity.card"), "exactly one link"},
		{rule("check parent never loops\notherwise fail with \"x\"\ncheck parent never loops"), "already says this"},
		{"one entity.card has name as enums \"a\"(both ways), one entity.box", "links to itself"},
	}
	for _, c := range cases {
		_, _, err := build(t, map[string]string{"box": "one entity.box has name", "card": c.card})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.card, err, c.want)
		}
	}
}

func TestSelfJoinErrors(t *testing.T) {
	m, _, err := build(t, map[string]string{"box": "one entity.box has name", "card": cards})
	if err != nil {
		t.Fatal(err)
	}
	link := func(line string) error {
		s, err := parser.ParseScenario("create-card.scenario.vf",
			"create one entity.card with name, box\nthen "+line+"\n")
		if err != nil {
			return err
		}
		return m.AddScenarios([]*parser.Scenario{s})
	}
	cases := []struct{ line, want string }{
		{"link other entity.card to other entity.card with relation new-relation", `on one side only`},
		{"link entity.card to other entity.box", `write "link entity.card to other entity.card"`},
		{"link entity.card to other entity.card", "has no default"},
		{"link entity.card to other entity.card with colour new-colour", `has no "colour"`},
		{`link entity.card to other entity.card with relation "nope"`, "not one of the values"},
	}
	for _, c := range cases {
		if err := link(c.line); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want %q", c.line, err, c.want)
		}
	}
}
