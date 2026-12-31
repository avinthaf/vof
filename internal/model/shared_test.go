package model

import (
	"strings"
	"testing"

	"vof/internal/parser"
)

func TestSharedChecks(t *testing.T) {
	const user = "--plural=users\none entity.user authenticates with email and password\none entity.user has unique email as email, name\none entity.user may have many entity.clubs\n"
	const club = "one entity.club has name\none entity.club may have many entity.users\n    with role as enums \"admin\", \"member\" with default \"member\"\n"
	const member = "(CHECK-MEMBER)\ncheck current entity.user has role in entity.club\n    or no entity.user has role in entity.club\n"
	const list = "check(CHECK-MEMBER)\nget entity.jobs for entity.club\notherwise fail with \"Members only.\"\n"
	const job = "one entity.job has title\none entity.job has one entity.club\n"

	for name, test := range map[string]struct{ extra, scenario, want string }{
		"used":            {member, list, ""},
		"unknown name":    {member, strings.Replace(list, "CHECK-MEMBER", "CHECK-ADMIN", 1), "no shared check called CHECK-ADMIN"},
		"no message":      {member, "check(CHECK-MEMBER)\nget entity.jobs for entity.club\n", "needs an \"otherwise"},
		"defined twice":   {member + member, list, "already defined"},
		"redefined":       {member, "check(CHECK-MEMBER) current entity.user has role in entity.club\nget entity.jobs for entity.club\notherwise(CHECK-MEMBER) fail with \"No.\"\n", "is a shared check"},
		"wrong prefix":    {strings.Replace(member, "CHECK-MEMBER", "MEMBER", 1), list, "needs a name above it"},
		"message with it": {member + "otherwise fail with \"No.\"\n", list, "needs a \"check\" line"},
	} {
		t.Run(name, func(t *testing.T) {
			err := func() error {
				var files []*parser.File
				for path, src := range map[string]string{"user.entity.vf": user, "club.entity.vf": club + test.extra, "job.entity.vf": job} {
					f, err := parser.Parse(path, src)
					if err != nil {
						return err
					}
					files = append(files, f)
				}
				s, err := parser.ParseScenario("view-jobs.scenario.vf", test.scenario)
				if err != nil {
					return err
				}
				m, _, err := Build(files)
				if err != nil {
					return err
				}
				return m.AddScenarios([]*parser.Scenario{s})
			}()
			switch {
			case test.want == "" && err != nil:
				t.Fatal(err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
}
