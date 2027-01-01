//go:build matrix

package matrix

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"vof/internal/generate"
	"vof/internal/model"
	"vof/internal/parser"
)

// build turns .vf files into an app, as "voc build" does.
func build(files map[string]string, module string) (map[string][]byte, error) {
	var entities []*parser.File
	var scenarios []*parser.Scenario
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if strings.HasSuffix(name, ".entity.vf") {
			f, err := parser.Parse(name, files[name])
			if err != nil {
				return nil, fmt.Errorf("parse: %w", err)
			}
			entities = append(entities, f)
		} else {
			s, err := parser.ParseScenario(name, files[name])
			if err != nil {
				return nil, fmt.Errorf("parse: %w", err)
			}
			scenarios = append(scenarios, s)
		}
	}
	m, _, err := model.Build(entities)
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	if err := m.AddScenarios(scenarios); err != nil {
		return nil, fmt.Errorf("scenario: %w", err)
	}
	return generate.Files(m, module)
}

func write(t *testing.T, root string, files map[string][]byte) {
	nested := filepath.Base(root) != "matrix"
	for path, data := range files {
		// One go.mod at the root lets Go build every app at once.
		if nested && (path == "go.mod" || path == "go.sum") {
			continue
		}
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

type app struct {
	name, about string
	spec        map[string]string
	files       map[string][]byte
}

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

var result = regexp.MustCompile(`(?m)^(ok|FAIL)[ \t]+(matrix/\S+)`)

// seed picks another set of projects, from MATRIX_SEED.
func seed() uint64 {
	n, _ := strconv.ParseUint(os.Getenv("MATRIX_SEED"), 10, 64)
	return max(n, 1)
}

func TestMatrix(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("set TEST_DATABASE_URL")
	}
	root := os.Getenv("MATRIX_DIR")
	if root == "" {
		root = t.TempDir()
	}
	os.RemoveAll(root)

	var apps []app
	refused := map[string]int{}
	add := func(about string, spec map[string]string) {
		name := fmt.Sprintf("p%03d", len(apps))
		files, err := build(spec, "matrix/"+name)
		if err != nil {
			refused[err.Error()+"\n      in "+about]++
			return
		}
		write(t, filepath.Join(root, name), files)
		apps = append(apps, app{name, about, spec, files})
	}
	for _, name := range slices.Sorted(maps.Keys(extras)) {
		add(name, extras[name])
	}
	for _, c := range pairwise(seed()) {
		add(describe(c), project(c))
	}
	t.Logf("%d projects built, %d refused", len(apps), len(refused))
	for reason := range refused {
		t.Errorf("voc refused: %s", reason)
	}

	write(t, root, map[string][]byte{"go.mod": []byte("module matrix\n\ngo 1.26\n")})
	if out, err := run(root, "mod", "tidy"); err != nil {
		t.Fatal(out)
	}
	if out, err := run(root, "vet", "./..."); err != nil {
		t.Fatalf("generated code does not compile:\n%.6000s", out)
	}
	out := test(t, root, names(apps))
	os.WriteFile(filepath.Join(root, "test.log"), []byte(out), 0o644)
	failures := map[string][]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*--- FAIL: (\w+).*\n((?:\s{4,}.*\n)*)`).FindAllStringSubmatch(out, -1) {
		failures[m[1]] = append(failures[m[1]], strings.TrimSpace(m[2]))
	}
	for _, name := range slices.Sorted(maps.Keys(failures)) {
		t.Errorf("%d× %s: %.400s", len(failures[name]), name, failures[name][0])
	}
	passed := 0
	for _, m := range result.FindAllStringSubmatch(out, -1) {
		if m[1] == "ok" {
			passed++
		}
	}
	t.Logf("%d of %d projects pass their tests", passed, len(apps))
	report(t, apps)
	if len(failures) > 0 {
		t.Log("fix the failures before sabotage")
		return
	}
	sabotage(t, root, apps)
}

func names(apps []app) []string {
	var out []string
	for _, a := range apps {
		out = append(out, a.name)
	}
	return out
}

// test runs each app's tests and returns output like "go test".
//
// Set MATRIX_CONTAINER to a running PostgreSQL container to run them inside it.
// Docker's port forwarding drops connections under this much load.
func test(t *testing.T, root string, names []string) string {
	container := os.Getenv("MATRIX_CONTAINER")
	if container == "" {
		out, _ := run(root, "test", "-count=1", "-p", "4", "./...")
		return out
	}
	bin := filepath.Join(root, "_bin")
	os.RemoveAll(bin)
	var out strings.Builder
	var lock sync.Mutex
	var wait sync.WaitGroup
	slots := make(chan struct{}, 6)
	for _, name := range names {
		wait.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wait.Done() }()
			cmd := exec.Command("go", "test", "-c", "-o", filepath.Join(bin, name+".test"), "./"+name+"/tests")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOOS=linux", "CGO_ENABLED=0")
			if said, err := cmd.CombinedOutput(); err != nil {
				lock.Lock()
				out.Write(said)
				lock.Unlock()
			}
		}()
	}
	wait.Wait()
	exec.Command("docker", "exec", container, "rm", "-rf", "/tmp/matrix").Run()
	if said, err := exec.Command("docker", "cp", bin, container+":/tmp/matrix").CombinedOutput(); err != nil {
		t.Fatalf("%s", said)
	}
	script := `cd /tmp/matrix
export TEST_DATABASE_URL='postgres://postgres:pw@127.0.0.1:5432/postgres?sslmode=disable'
ls *.test | xargs -P 4 -I{} sh -c 'n={}; n=${n%.test}; if ./{} -test.v > $n.log 2>&1; then r=ok; else r=FAIL; fi; echo "$r matrix/$n/tests" >> $n.log'
cat *.log`
	said, _ := exec.Command("docker", "exec", container, "sh", "-c", script).CombinedOutput()
	out.Write(said)
	return out.String()
}

// report counts the reasons promises went unproven.
func report(t *testing.T, apps []app) {
	line := regexp.MustCompile(`^[^:]+:\d+: (.*) \(([^()]*(?:\([^()]*\))?[^()]*)\)$`)
	reasons := map[string]int{}
	example := map[string]string{}
	for _, a := range apps {
		for _, missing := range generate.Untested(a.files) {
			reason := missing
			if m := line.FindStringSubmatch(missing); m != nil {
				reason = m[2]
				if reason == "voc writes no test for this yet" {
					reason += ": " + regexp.MustCompile(`^[a-z-]+: `).ReplaceAllString(m[1], "")
				}
			}
			reasons[reason]++
			example[reason] = a.name + " " + missing
		}
	}
	for _, reason := range slices.Sorted(maps.Keys(reasons)) {
		t.Logf("not tested %d×: %s\n      e.g. %s", reasons[reason], reason, example[reason])
	}
}

// A sabotage changes one thing a .vf file says.
type change struct {
	kind, file string
	needs      string // without this file, the change does nothing
	edit       func(string) (string, bool)
}

func swap(pattern, with string) func(string) (string, bool) {
	re := regexp.MustCompile(pattern)
	return func(s string) (string, bool) {
		at := re.FindStringSubmatchIndex(s)
		if at == nil {
			return s, false
		}
		return s[:at[0]] + string(re.ExpandString(nil, with, s, at)) + s[at[1]:], true
	}
}

// bump adds to the first number the pattern captures.
func bump(pattern string, by int) func(string) (string, bool) {
	re := regexp.MustCompile(pattern)
	return func(s string) (string, bool) {
		at := re.FindStringSubmatchIndex(s)
		if at == nil {
			return s, false
		}
		n, _ := strconv.Atoi(s[at[2]:at[3]])
		return s[:at[2]] + strconv.Itoa(n+by) + s[at[3]:], true
	}
}

var changes = []change{
	{kind: "anyone may add", file: "add-club-member.scenario.vf", edit: swap(`(has role) "admin" (in entity.club or no [^\n]*)`, "$1 $2")},
	{kind: "no admin fallback", file: "add-club-member.scenario.vf", edit: swap(` or no [^\n]*`, "")},
	{kind: "outsiders may be added", file: "add-club-member.scenario.vf", edit: swap(`check entity.user belongs[^\n]*\n((?s:.*))otherwise fail with "Other org."\n`, "$1")},
	{kind: "may add twice", file: "add-club-member.scenario.vf", edit: swap(`check entity.user has no[^\n]*\n((?s:.*))otherwise fail with "Already [^\n]*\n`, "$1")},
	{kind: "any role passes", file: "club.entity.vf", edit: swap(`(current entity.user has role) "admin"`, "$1")},
	{kind: "no other way in", file: "club.entity.vf", edit: swap(` or no [^\n]*`, "")},
	{kind: "no membership check", file: "create-job.scenario.vf", edit: swap(`(?s)^check[^\n]*\ncheck[^\n]*\n(.*)otherwise[^\n]*\notherwise[^\n]*\n`, "$1")},
	{kind: "creator gets no role", file: "create-club.scenario.vf", edit: swap(` with role "admin"`, "")},
	{kind: "creator does not join", file: "create-club.scenario.vf", edit: swap(`then link entity.club to current entity.user[^\n]*\n`, "")},
	{kind: "every club listed", file: "view-clubs.scenario.vf", edit: swap(`(?s)check each[^\n]*\n(get[^\n]*\n)otherwise skip it\n`, "$1")},
	{kind: "admins' clubs only", file: "view-clubs.scenario.vf", edit: swap(`check each\(CHECK-CLUB-MEMBER\)`, "check each(CHECK-CLUB-ADMIN)")},
	{kind: "anyone reads a club", file: "view-clubs.scenario.vf", edit: swap(`(?s)\(ONE\)\ncheck[^\n]*\n(get[^\n]*\n)otherwise[^\n]*\n`, "(ONE)\n$1")},
	{kind: "anyone reads a job", file: "view-clubs.scenario.vf", edit: swap(`(?s)\(JOB\)\ncheck[^\n]*\n(get[^\n]*\n)otherwise[^\n]*\n`, "(JOB)\n$1")},
	{kind: "admins read jobs", file: "view-clubs.scenario.vf", edit: swap(`(\(JOB\)\ncheck\(CHECK-CLUB)-MEMBER`, "$1-ADMIN")},
	{kind: "anyone sees members", file: "view-clubs.scenario.vf", edit: swap(`(?s)\(PEOPLE\)\ncheck[^\n]*\n(get[^\n]*\n)otherwise[^\n]*\n`, "(PEOPLE)\n$1")},
	{kind: "admins see members", file: "view-clubs.scenario.vf", edit: swap(`(\(PEOPLE\)\ncheck\(CHECK-CLUB)-MEMBER`, "$1-ADMIN")},
	{kind: "later expiry", file: "invite.entity.vf", edit: bump(`(\d+) days from now`, 1)},
	{kind: "creator is no admin", file: "create-team.scenario.vf", edit: swap(`rank to "admin"`, `rank to "member"`)},
	{kind: "no rank set", file: "create-team.scenario.vf", edit: swap(`then update [^\n]*\n`, "")},
	{kind: "no open door", file: "create-hall.scenario.vf", edit: swap(`\s+or no entity\.user has rank[^\n]*`, "")},
	{kind: "no own rank", file: "create-hall.scenario.vf", edit: swap(`current entity\.user has rank "admin"\n\s+or `, "")},
	{kind: "anyone adds halls", file: "create-hall.scenario.vf", edit: swap(`check current entity\.user has rank[^\n]*\n[^\n]*\n((?s).*)otherwise fail with "Admins only\."\n`, "$1")},
	{kind: "anyone joins people", file: "add-team-member.scenario.vf", edit: swap(`check current entity\.user has rank[^\n]*\n[^\n]*\n((?s).*)otherwise fail with "Admins only\."\n`, "$1")},
	{kind: "no first admin", file: "add-team-member.scenario.vf", edit: swap(`\s+or no entity\.user has rank[^\n]*`, "")},
	{kind: "only newcomers", file: "add-team-member.scenario.vf", edit: swap(`\s+or belongs to current entity\.team`, "")},
	{kind: "same rank again", file: "add-team-member.scenario.vf", edit: swap(`check entity\.user has no rank[^\n]*\n((?s).*)otherwise fail with "Already[^\n]*\n`, "$1")},
	{kind: "no last admin rule", file: "team.entity.vf", edit: swap(`\(RULE-001\)\ncheck[^\n]*\notherwise[^\n]*\n`, "")},
	{kind: "keeps members instead", file: "team.entity.vf", edit: swap(`rank "admin"`, `rank "member"`)},
	{kind: "rank history dropped", file: "user.entity.vf", edit: swap(`log entity\.user updates in rank\n`, "")},
	{kind: "parents may loop", file: "card.entity.vf", edit: swap(`\(RULE-001\)\ncheck[^\n]*\notherwise[^\n]*\n`, "")},
	{kind: "blockers may loop", file: "card.entity.vf", edit: swap(`\(RULE-002\)\ncheck[^\n]*\notherwise[^\n]*\n`, "")},
	{kind: "wrong value loops", file: "card.entity.vf", edit: swap(`check relation "blocks"`, `check relation "follows"`)},
	{kind: "boxes may differ", file: "card.entity.vf", edit: swap(`\(RULE-003\)\ncheck[^\n]*\notherwise[^\n]*\n`, "")},
	{kind: "kept twice", file: "card.entity.vf", edit: swap(`\(both ways\)`, "")},
	{kind: "pair history dropped", file: "card.entity.vf", edit: swap(`, parent, relation\n`, ", parent\n")},
	{kind: "parent history dropped", file: "card.entity.vf", edit: swap(`, parent, relation\n`, ", relation\n")},
	{kind: "managers may loop", file: "user.entity.vf", edit: swap(`\(RULE-001\)\ncheck manager[^\n]*\notherwise[^\n]*\n`, "")},
	{kind: "create links nothing", file: "create-card.scenario.vf", edit: swap(`then link entity\.card to other[^\n]*\n`, "")},
	{kind: "update links nothing", file: "update-card.scenario.vf", edit: swap(`then link entity\.card to other[^\n]*\n`, "")},
	{kind: "direction swapped", file: "create-note.scenario.vf", edit: swap(`link other entity\.note to entity\.note`, "link entity.note to other entity.note")},
	{kind: "kind fixed", file: "create-note.scenario.vf", edit: swap(`with kind new-kind,`, `with kind "cites",`)},
	{kind: "any block links", file: "update-note.scenario.vf", edit: swap(`(update entity\.note with body\n)`, "${1}then link other entity.note to entity.note with kind new-kind?, reason new-reason?\n")},
	{kind: "list wants admins", file: "view-jobs.scenario.vf", edit: swap(`has role`, `has role "admin"`)},
	{kind: "no list check", file: "view-jobs.scenario.vf", edit: swap(`(?s)^check [^\n]*\n(.*)otherwise [^\n]*\n`, "$1")},
	{kind: "no membership rule", file: "job.entity.vf", edit: swap(`check doer[^\n]*\notherwise [^\n]*\n`, "")},
	{kind: "cascade becomes block", file: "card.entity.vf", edit: swap(`on delete remove`, "on delete block")},
	{kind: "clear becomes block", file: "tag.entity.vf", edit: swap(`on delete clear`, "on delete block")},
	{kind: "a longer limit", file: ".entity.vf", edit: bump(`at most (\d+) characters`, 7)},
	{kind: "a shorter minimum", file: ".entity.vf", edit: bump(`at least (\d+)`, -1)},
	{kind: "no unique", file: "item.entity.vf", edit: swap(`unique (code|contact|amount|due-date)`, "$1")},
	{kind: "another default", file: "item.entity.vf", edit: swap(`with default "a-low"`, `with default "b-high"`)},
	{kind: "no default now", file: "item.entity.vf", edit: swap(` with default now`, "")},
	{kind: "no rule", file: "item.entity.vf", edit: swap(`check helper belongs to the entity.group\notherwise [^\n]*\n`, "")},
	{kind: "no creation log", file: "item.entity.vf", edit: swap(`log entity.item creation\n`, "")},
	{kind: "no update log", file: "item.entity.vf", edit: swap(`log entity.item updates in [^\n]*\n(log entity.item deletion)`, "$1")},
	{kind: "a shorter update log", file: "item.entity.vf", edit: swap(`(updates in title, code), [a-z-]+`, "$1")},
	{kind: "no deletion log", file: "item.entity.vf", needs: "delete-item.scenario.vf", edit: swap(`log entity.item deletion\n`, "")},
	{kind: "cascade becomes block", file: "note.entity.vf", needs: "delete-item.scenario.vf", edit: swap(`on delete (remove|clear)`, "on delete block")},
	{kind: "block becomes remove", file: "note.entity.vf", needs: "delete-item.scenario.vf", edit: swap(`on delete block`, "on delete remove")},
	{kind: "no create check", file: "create-item.scenario.vf", edit: swap(`(?s)^check current[^\n]*\n(.*)otherwise [^\n]*\n`, "$1")},
	{kind: "no join check", file: "create-group.scenario.vf", edit: swap(`(?s)^check current[^\n]*\n(.*)otherwise [^\n]*\n`, "$1")},
	{kind: "no join link", file: "create-group.scenario.vf", edit: swap(`then link [^\n]*\n`, "")},
	{kind: "another message", file: ".scenario.vf", edit: swap(`fail with "`, `fail with "Sorry. `)},
	{kind: "no update check", file: "update-item.scenario.vf", edit: swap(`check entity.item belongs[^\n]*\nupdate entity.item([^\n]*)\notherwise [^\n]*`, "update entity.item$1")},
	{kind: "a shorter update list", file: "update-item.scenario.vf", edit: swap(`update entity.item with title, `, "update entity.item with ")},
	{kind: "a longer update list", file: "update-item.scenario.vf", edit: swap(`with title, level`, "with title, level, code")},
	{kind: "no delete check", file: "delete-item.scenario.vf", edit: swap(`(?s)check [^\n]*\n(delete [^\n]*\n)otherwise [^\n]*\n`, "$1")},
	{kind: "the other direction", file: "view-items.scenario.vf", edit: swap(` descending`, " climbing")},
	{kind: "the other direction", file: "view-items.scenario.vf", edit: swap(` ascending`, " descending")},
	{kind: "the other direction", file: "view-items.scenario.vf", edit: swap(` climbing`, " ascending")},
	{kind: "a bigger page", file: "view-items.scenario.vf", edit: bump(`at most (\d+)`, 3)},
	{kind: "another page size", file: "view-items.scenario.vf", edit: bump(`default (\d+)`, 1)},
	{kind: "no order", file: "view-items.scenario.vf", edit: swap(`order by [^\n]*\n`, "")},
	{kind: "checks reversed", file: "alert-on-item.scenario.vf", edit: func(s string) (string, bool) {
		if strings.Contains(s, " is not ") {
			return strings.Replace(s, " is not ", " is ", 1), true
		}
		return swap(`(check [^\n]*) is `, "$1 is not ")(s)
	}},
	{kind: "no checks", file: "alert-on-item.scenario.vf", edit: swap(`(?s)check [^\n]*\n(.*)otherwise do nothing\n`, "$1")},
	{kind: "other words", file: "alert-on-item.scenario.vf", edit: swap(`"Look at `, `"See `)},
	{kind: "no when file", file: "alert-on-item.scenario.vf", edit: func(string) (string, bool) { return "", true }},
}

// sabotage changes one line at a time, keeping the original tests.
func sabotage(t *testing.T, root string, apps []app) {
	type mutant struct {
		name, kind, app, about string
	}
	var mutants []mutant
	perKind := map[string]int{}
	limit, _ := strconv.Atoi(os.Getenv("MATRIX_PER_KIND"))
	if limit == 0 {
		limit = 4
	}
	for _, a := range apps {
		for i, c := range changes {
			if perKind[c.kind] >= limit || c.needs != "" && a.spec[c.needs] == "" {
				continue
			}
			for _, file := range slices.Sorted(maps.Keys(a.spec)) {
				if !strings.HasSuffix(file, c.file) {
					continue
				}
				text, ok := c.edit(a.spec[file])
				if !ok || text == a.spec[file] {
					continue
				}
				spec := maps.Clone(a.spec)
				if spec[file] = text; text == "" {
					delete(spec, file)
				}
				name := fmt.Sprintf("m%s_%02d", a.name[1:], i)
				files, err := build(spec, "matrix/"+name)
				if err != nil {
					continue // the change is not a valid project
				}
				// Keep the original tests, pointed at the sabotaged app.
				for path := range files {
					if strings.HasPrefix(path, "tests/") {
						delete(files, path)
					}
				}
				for path, data := range a.files {
					if strings.HasPrefix(path, "tests/") {
						files[path] = bytes.ReplaceAll(data, []byte(`"matrix/`+a.name+`/`), []byte(`"matrix/`+name+`/`))
					}
				}
				write(t, filepath.Join(root, name), files)
				perKind[c.kind]++
				mutants = append(mutants, mutant{name, c.kind + " in " + file, a.name, a.about})
				break
			}
		}
	}
	// Originals are done, so remove them to save time.
	for _, a := range apps {
		os.Rename(filepath.Join(root, a.name), filepath.Join(root, "_"+a.name))
	}
	var built []string
	for _, m := range mutants {
		built = append(built, m.name)
	}
	out := test(t, root, built)
	os.WriteFile(filepath.Join(root, "sabotage.log"), []byte(out), 0o644)
	outcome := map[string]string{}
	for _, m := range result.FindAllStringSubmatch(out, -1) {
		outcome[strings.Split(m[2], "/")[1]] = m[1]
	}
	caught := 0
	survived := map[string][]string{}
	for _, m := range mutants {
		built := !strings.Contains(out, "# matrix/"+m.name+"/")
		switch {
		case !built:
			t.Errorf("sabotage did not compile: %s %s", m.name, m.kind)
		case outcome[m.name] == "ok":
			survived[m.kind] = append(survived[m.kind], m.name+" (original _"+m.app+") "+m.about)
		default:
			caught++
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(survived)) {
		t.Errorf("unnoticed %d×: %s\n      e.g. %s", len(survived[kind]), kind, survived[kind][0])
	}
	t.Logf("%d of %d sabotages caught", caught, len(mutants))
}
