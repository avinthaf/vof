package generate

// The helpers that every generated test shares.
var harnessSource = replaceTildes(`
{{define "harness"}}// Package tests calls the app's API against a real PostgreSQL.
// Run it with: TEST_DATABASE_URL=postgres://... go test ./tests
package tests

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
{{- if .SignIn}}
	"golang.org/x/crypto/bcrypt"
{{- end}}

	"{{.Module}}/db/migrations"
	"{{.Module}}/internal/dal"
	"{{.Module}}/internal/server"
)

// row is a record's columns, or a request's JSON keys.
type row map[string]any

type app struct {
	t      *testing.T
	db     *pgxpool.Pool
	routes http.Handler
	drain  func(context.Context)
	last   int
}

// start gives a test its own empty schema, and drops it afterwards.
func start(t *testing.T) *app {
	t.Helper()
	address := os.Getenv("TEST_DATABASE_URL")
	u, err := url.Parse(address)
	if address == "" || err != nil {
		t.Fatal("set TEST_DATABASE_URL to a postgres:// address")
	}
	admin, err := sql.Open("pgx", address)
	if err != nil {
		t.Fatal(err)
	}
	schema := "vof_test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		admin.Close()
	})

	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	files, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	goose.SetBaseFS(migrations.Files)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(files, "."); err != nil {
		t.Fatal(err)
	}

	// Each table counts from its own start, so swapped IDs never match.
	if _, err := files.Exec(separateIDs); err != nil {
		t.Fatal(err)
	}

	db, err := dal.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close) // runs before the schema is dropped
	routes, _, drain := server.New(db)
	return &app{t: t, db: db, routes: routes, drain: drain}
}

const separateIDs = ~DO $$
DECLARE name text; start bigint := 1000;
BEGIN
	FOR name IN SELECT table_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name = 'id' AND is_identity = 'YES'
		ORDER BY table_name
	LOOP
		EXECUTE format('ALTER TABLE %I ALTER COLUMN id RESTART WITH %s', name, start);
		start := start + 1000;
	END LOOP;
END $$~

// next numbers values, so unique ones never clash.
func (a *app) next() int {
	a.last++
	return a.last
}

// insert puts a record straight into the database, to set a test up.
func (a *app) insert(table string, values row) int64 {
	a.t.Helper()
	var columns, marks []string
	var args []any
	for _, column := range slices.Sorted(maps.Keys(values)) {
		args = append(args, values[column])
		columns = append(columns, column)
		marks = append(marks, fmt.Sprintf("$%d", len(args)))
	}
	query := "INSERT INTO " + table + " DEFAULT VALUES"
	if len(args) > 0 {
		query = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table,
			strings.Join(columns, ", "), strings.Join(marks, ", "))
	}
	var id int64
	if err := a.db.QueryRow(context.Background(), query+" RETURNING id", args...).Scan(&id); err != nil {
		a.t.Fatalf("setting up %s: %v", table, err)
	}
	return id
}

{{- if .Pairs}}
// join puts two records together. A pair already there is left alone.
func (a *app) join(table string, values row) {
	a.t.Helper()
	var columns, marks []string
	var args []any
	for _, column := range slices.Sorted(maps.Keys(values)) {
		args = append(args, values[column])
		columns = append(columns, column)
		marks = append(marks, fmt.Sprintf("$%d", len(args)))
	}
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT DO NOTHING", table,
		strings.Join(columns, ", "), strings.Join(marks, ", "))
	if _, err := a.db.Exec(context.Background(), query, args...); err != nil {
		a.t.Fatalf("setting up %s: %v", table, err)
	}
}
{{end}}
// expectCount checks how many rows a query counts.
func (a *app) expectCount(want int, query string, args ...any) {
	a.t.Helper()
	var got int
	if err := a.db.QueryRow(context.Background(), query, args...).Scan(&got); err != nil {
		a.t.Fatal(err)
	}
	if got != want {
		a.t.Errorf("%s %v: got %d, want %d", query, args, got, want)
	}
}

// expectColumn checks one stored value. The text is read as the column's type.
func (a *app) expectColumn(table string, id int64, column, kind string, value any) {
	a.t.Helper()
	a.expectCount(1, fmt.Sprintf("SELECT count(*) FROM %s WHERE id = $1 AND %s = $2::text::%s", table, column, kind),
		id, fmt.Sprint(value))
}

{{if .Keeps -}}
// expectRule checks that the database itself refuses a change.
// An empty message means it must be allowed.
func (a *app) expectRule(message, query string, args ...any) {
	a.t.Helper()
	_, err := a.db.Exec(context.Background(), query, args...)
	switch {
	case message == "" && err != nil:
		a.t.Fatal(err)
	case message != "" && (err == nil || !strings.Contains(err.Error(), message)):
		a.t.Errorf("want %q, got %v", message, err)
	}
}

{{end -}}
// expectEmpty checks that a column holds nothing.
func (a *app) expectEmpty(table string, id int64, column string) {
	a.t.Helper()
	a.expectCount(1, fmt.Sprintf("SELECT count(*) FROM %s WHERE id = $1 AND %s IS NULL", table, column), id)
}

// person is someone signed in. A nil person is signed out.
type person struct {
	id     int64
	cookie *http.Cookie
}

type reply struct {
	t      *testing.T
	status int
	body   map[string]any
	cookie []*http.Cookie
}

// call sends one request, then does any waiting "when" work.
func (a *app) call(who *person, method, path string, body row) reply {
	a.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		a.t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(data))
	if who != nil {
		request.AddCookie(who.cookie)
	}
	recorder := httptest.NewRecorder()
	a.routes.ServeHTTP(recorder, request)
	out := reply{t: a.t, status: recorder.Code, cookie: recorder.Result().Cookies()}
	json.Unmarshal(recorder.Body.Bytes(), &out.body)
	a.drain(context.Background())
	return out
}

// expect checks the status, and words the errors must hold.
func (r reply) expect(status int, words ...string) reply {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("got %d %v, want %d", r.status, r.body, status)
	}
	text := fmt.Sprint(r.body["errors"])
	for _, word := range words {
		if !strings.Contains(text, word) {
			r.t.Errorf("errors %s do not mention %q", text, word)
		}
	}
	return r
}

// id is the ID of the record in the reply.
func (r reply) id() int64 {
	n, _ := r.body["id"].(float64)
	return int64(n)
}

// ids lists the records on a page.
func (r reply) ids() []int64 {
	var out []int64
	items, _ := r.body["items"].([]any)
	for _, item := range items {
		n, _ := item.(map[string]any)["id"].(float64)
		out = append(out, int64(n))
	}
	return out
}

const password = "test-password"

{{- if .SignIn}}

// signedIn signs an existing {{.SignIn}} in.
func (a *app) signedIn(id int64) *person {
	a.t.Helper()
	var name string
	if err := a.db.QueryRow(context.Background(), "SELECT {{.Field}} FROM {{.Table}} WHERE id = $1", id).Scan(&name); err != nil {
		a.t.Fatal(err)
	}
	out := a.call(nil, "POST", "/login", row{"{{.Key}}": name, "password": password})
	if len(out.cookie) == 0 {
		a.t.Fatalf("could not sign in: %d %v", out.status, out.body)
	}
	return &person{id: id, cookie: out.cookie[0]}
}

func passwordHash() string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return string(hash)
}
{{- end}}

// fit keeps a sample text within a field's limits.
func fit(text string, atLeast, atMost int) string {
	if missing := atLeast - len(text); missing > 0 {
		text += strings.Repeat("x", missing)
	}
	if atMost > 0 && len(text) > atMost {
		text = text[len(text)-atMost:] // the end holds the number
	}
	return text
}

func someTime() time.Time { return time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC) }

const anHour = time.Hour

{{range .Factories}}
{{.}}
{{end}}{{end}}
`)
