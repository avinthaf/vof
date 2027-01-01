package parser

import (
	"strings"
	"testing"
	"time"
)

func TestEntityWording(t *testing.T) {
	src := `# metadata
--plural=staff

one entity.member has
    name with at most 100 characters,
    unique email as email
one entity.member may have one entity.team
one entity.member may have many entity.tasks
one entity.member has many entity.badges
one entity.member authenticates with email and password`

	f, err := Parse("member.entity.vf", src)
	if err != nil {
		t.Fatal(err)
	}
	if f.Plural != "staff" || f.SignIn == nil || f.SignIn.Field != "email" || len(f.Fields) != 2 {
		t.Fatalf("got %+v", f)
	}
	r := f.Relations
	if len(r) != 3 || !r[0].Optional || !r[1].Many || !r[1].Optional || !r[2].Many || r[2].Optional {
		t.Errorf("relations: got %+v", r)
	}
}

func TestWrappedFieldsLimitsAndDeletes(t *testing.T) {
	src := `# a comment
one entity.user may have
  nickname with at least 2 and at most 30 characters,
  birthday as date
one entity.user may have one entity.team on delete clear`

	f, err := Parse("user.entity.vf", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fields) != 2 || *f.Fields[0].AtLeast != 2 || *f.Fields[0].AtMost != 30 ||
		!f.Fields[1].Optional || f.Fields[1].Line != 4 {
		t.Errorf("fields: got %+v", f.Fields)
	}
	if len(f.Relations) != 1 || f.Relations[0].OnDelete != "clear" {
		t.Errorf("links: got %+v", f.Relations)
	}
}

func TestEnumsDefaultsAndNamedLinks(t *testing.T) {
	src := `one entity.task has
    status as enums "to do", "done" with default "to do",
    one entity.user with fieldname reporter
    one entity.team
one entity.task may have
    estimate as time-dd:hh:mm,
    due-date as date`

	f, err := Parse("task.entity.vf", src)
	if err != nil {
		t.Fatal(err)
	}
	status := f.Fields[0]
	if status.Type != "enums" || len(status.Values) != 2 || *status.Default != "to do" || f.Fields[1].Type != "time" {
		t.Errorf("fields: got %+v", f.Fields)
	}
	if len(f.Relations) != 2 || f.Relations[0].Name != "reporter" || f.Relations[1].Target != "team" {
		t.Errorf("links: got %+v", f.Relations)
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		"a entity.user has name":                             `1:1: expected "one"`,
		"one entity.team has name":                           "1:5: this file can only define entity.user",
		"one entity.user owns name":                          `expected "has" or "may have"`,
		"one entity.user has name\n--plural=people":          "at the top",
		"one entity.user has age as integer":                 "expected a type",
		"one entity.user has name of 3":                      "unexpected words",
		"one entity.user has name,":                          "expected a field name",
		"one entity.user has name with at most 5":            `expected "characters"`,
		"one entity.user has id":                             "expected a field name",
		"deleting one entity.user deletes its x":             "on delete",
		"one entity.user has one entity.team on delete drop": `expected "block"`,
	}
	for src, want := range cases {
		_, err := Parse("user.entity.vf", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}

	_, err := Parse("user.entity.vf", "bad\nworse")
	if err == nil || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("want two errors, got %v", err)
	}
}

func TestDefaultNow(t *testing.T) {
	f, err := Parse("note.entity.vf", "one entity.note has sent-at as datetime with default now")
	if err != nil || *f.Fields[0].Default != "now" {
		t.Fatal(err)
	}
	if _, err := Parse("note.entity.vf", "one entity.note has title with default now"); err == nil {
		t.Error(`"now" was accepted on text`)
	}
}

func TestRules(t *testing.T) {
	f, err := Parse("task.entity.vf", "(A)\n# note\ncheck assignee belongs to the entity.team\notherwise fail with \"no\"\n"+
		"check reporter belongs to the entity.team\n  otherwise fail with \"no\"")
	if err != nil || len(f.Rules) != 2 || f.Rules[0].Name != "A" || f.Rules[1].Name != "RULE-002" {
		t.Fatal(f.Rules, err)
	}
	for _, src := range []string{"(A)", "check a belongs to the entity.team", "otherwise fail with \"no\""} {
		if _, err := Parse("task.entity.vf", src); err == nil {
			t.Errorf("%q: no error", src)
		}
	}
}

func TestSecretsAndFromNow(t *testing.T) {
	f, err := Parse("invite.entity.vf", "one entity.invite has\n    unique token as secret,\n"+
		"    expires-at as datetime with default 7 days from now")
	if err != nil {
		t.Fatal(err)
	}
	if f.Fields[0].Type != "secret" || !f.Fields[0].Unique || f.Fields[1].Ahead != 7*24*time.Hour {
		t.Errorf("fields: got %+v", f.Fields)
	}
	for line, want := range map[string]string{
		"may have token as secret":                          `must be stated with "has"`,
		"has token as secret with at most 10 characters":    "takes no default or limits",
		"has due as date with default 1 day from now":       "only works on datetime",
		"has due as datetime with default 0 days from now":  "from 1 to 10000",
		"has due as datetime with default 1 year from now":  `expected "minutes"`,
		"has due as datetime with default 1 day after that": `expected "from now"`,
	} {
		_, err := Parse("invite.entity.vf", "one entity.invite "+line)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", line, err, want)
		}
	}
}
