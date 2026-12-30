package generate

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"vof/internal/model"
	"vof/internal/parser"
)

// The output for the kanban files must match the saved files exactly.
// After a wanted change, rebuild testdata/kanban/expected with "voc build".
func TestKanban(t *testing.T) {
	dir := "testdata/kanban"
	read := func(name string) string {
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(src)
	}
	var parsed []*parser.File
	for _, name := range []string{"user.entity.vf", "team.entity.vf", "task.entity.vf", "notification.entity.vf"} {
		f, err := parser.Parse(name, read(name))
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, f)
	}
	var scenarios []*parser.Scenario
	for _, name := range []string{"create-user.scenario.vf", "create-team.scenario.vf", "create-task.scenario.vf", "delete-task.scenario.vf", "update-task.scenario.vf",
		"create-assignee-task-notification.scenario.vf",
		"read-notifications.scenario.vf"} {
		s, err := parser.ParseScenario(name, read(name))
		if err != nil {
			t.Fatal(err)
		}
		scenarios = append(scenarios, s)
	}
	m, _, err := model.Build(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AddScenarios(scenarios); err != nil {
		t.Fatal(err)
	}
	got, err := Files(m, "app")
	if err != nil {
		t.Fatal(err)
	}

	expected := os.DirFS(filepath.Join(dir, "expected"))
	count := 0
	err = fs.WalkDir(expected, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
			return err
		}
		count++
		want, err := fs.ReadFile(expected, path)
		if err != nil {
			return err
		}
		if string(got[path]) != string(want) {
			t.Errorf("%s differs.\n--- got\n%s\n--- want\n%s", path, got[path], want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != len(got) {
		t.Errorf("generated %d files, expected %d", len(got), count)
	}
}

func TestUntested(t *testing.T) {
	got := Untested(map[string][]byte{
		coveragePath:        []byte(Header + "\n" + notTested + "a.vf:1: a promise (why)\n// b.vf:2: a proven one\n"),
		"internal/x_gen.go": []byte(notTested + "ignored\n"),
	})
	if len(got) != 1 || got[0] != "a.vf:1: a promise (why)" {
		t.Fatal(got)
	}
}

// A promise no test writer handles must still be reported.
func TestForgottenPromiseIsReported(t *testing.T) {
	l := &ledger{known: map[string]bool{}, proven: map[string]string{}, why: map[string]string{}}
	l.need("a", "a.vf:1", "something new")
	got := Untested(map[string][]byte{coveragePath: l.report()})
	if len(got) != 1 || got[0] != "a.vf:1: something new (voc writes no test for this yet)" {
		t.Fatal(got)
	}
}
