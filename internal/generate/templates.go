package generate

// The Go code for each layer. "~" stands for a backquote in the output.
var source = replaceTildes(`
{{define "errors"}}package domain

// Conflict means a value is already in use.
type Conflict string

func (c Conflict) Error() string { return string(c) }

// Missing means a related record does not exist.
type Missing string

func (m Missing) Error() string { return string(m) }
{{end}}

{{define "dac"}}// Package dac holds the data access contracts.
package dac

import (
	"context"
{{if .Create}}
	"{{.Module}}/internal/domain"
{{end}})

// {{.Name}}Store is what the service needs from {{.Name}} storage.
type {{.Name}}Store interface {
{{- if .Create}}
	Create(ctx context.Context, record *domain.{{.Name}}{{if .Create.Password}}, passwordHash string{{end}}) error
{{- range .Create.Uniques}}
	{{.Name}}Exists(ctx context.Context, value string) (bool, error)
{{- end}}
{{- end}}
{{- if .SignIn}}
	Credentials(ctx context.Context, value string) (id int64, passwordHash string, found bool, err error)
{{- end}}
{{- range .Getters}}
	{{.Method}}(ctx context.Context, id int64) (*int64, error)
{{- end}}
{{- range .Setters}}
	{{.Method}}(ctx context.Context, id, linked int64) error
{{- end}}
{{- if .Exists}}
	Exists(ctx context.Context, id int64) (bool, error)
{{- end}}
}
{{end}}

{{define "dal"}}// Package dal implements the data access contracts with PostgreSQL.
package dal

import (
	"context"
{{- if or .Create .SignIn}}
	"errors"
{{- end}}

{{if .SignIn}}	"github.com/jackc/pgx/v5"
{{end}}	"github.com/jackc/pgx/v5/pgxpool"
{{- if .Create}}
	"github.com/jackc/pgx/v5/pgconn"

	"{{.Module}}/internal/domain"
{{- end}}
)

// {{.Name}}Store reads and writes the {{.Var}} table.
type {{.Name}}Store struct {
	db *pgxpool.Pool
}

// New{{.Name}}Store returns a store that uses the given pool.
func New{{.Name}}Store(db *pgxpool.Pool) *{{.Name}}Store {
	return &{{.Name}}Store{db: db}
}
{{with .Create}}
// Create saves the record and sets its ID.
func (s *{{$.Name}}Store) Create(ctx context.Context, record *domain.{{$.Name}}{{if .Password}}, passwordHash string{{end}}) error {
	err := conn(ctx, s.db).QueryRow(ctx,
		~{{if .Columns}}INSERT INTO {{$.Table}} ({{.Columns}}) VALUES ({{.Placeholders}}) RETURNING id{{else}}INSERT INTO {{$.Table}} DEFAULT VALUES RETURNING id{{end}}~,
{{- range .Inputs}}
		record.{{.Name}},
{{- end}}
{{- if .Password}}
		passwordHash,
{{- end}}
	).Scan(&record.ID)

	// The database is the last guard when two requests arrive together.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.ConstraintName {
{{- range .Uniques}}
		case "{{.Constraint}}":
			return domain.Conflict("{{.Message}}")
{{- end}}
{{- range .Links}}
		case "{{.Constraint}}":
			return domain.Missing("{{.Message}}")
{{- end}}
		}
	}
	return err
}
{{range .Uniques}}
// {{.Name}}Exists reports whether the value is already in use.
func (s *{{$.Name}}Store) {{.Name}}Exists(ctx context.Context, value string) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, value).Scan(&found)
	return found, err
}
{{end}}{{end}}
{{- if .Exists}}
// Exists reports whether a record has this ID.
func (s *{{.Name}}Store) Exists(ctx context.Context, id int64) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~SELECT EXISTS (SELECT 1 FROM {{.Table}} WHERE id = $1)~, id).Scan(&found)
	return found, err
}
{{end}}
{{- with .SignIn}}
// Credentials finds who signs in with this value.
func (s *{{.Name}}Store) Credentials(ctx context.Context, value string) (int64, string, bool, error) {
	var id int64
	var hash string
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, value).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, nil
	}
	return id, hash, err == nil, err
}
{{end}}
{{- range .Getters}}
// {{.Method}} reads a link and locks the row until the request ends.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id int64) (*int64, error) {
	var linked *int64
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id).Scan(&linked)
	return linked, err
}
{{end}}
{{- range .Setters}}
// {{.Method}} sets a link.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id, linked int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Query}}~, id, linked)
	return err
}
{{end}}{{end}}

{{define "dac-tx"}}package dac

import "context"

// Transactor makes every change in fn succeed or fail together.
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}
{{end}}

{{define "dal-tx"}}package dal

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// conn returns the current transaction, or the pool when there is none.
func conn(ctx context.Context, pool *pgxpool.Pool) querier {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx
	}
	return pool
}

// Transactor runs work inside one database transaction.
type Transactor struct {
	db *pgxpool.Pool
}

// NewTransactor returns a transactor that uses the given pool.
func NewTransactor(db *pgxpool.Pool) *Transactor {
	return &Transactor{db: db}
}

// InTx saves the changes only when fn returns no error.
func (t *Transactor) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return pgx.BeginFunc(ctx, t.db, func(tx pgx.Tx) error {
		return fn(context.WithValue(ctx, txKey{}, tx))
	})
}
{{end}}

{{define "service"}}// Package service holds the scenario logic.
package service

import (
	"context"
{{- if .DomainDates}}
	"time"
{{- end}}
{{if .Create.Password}}
	"golang.org/x/crypto/bcrypt"
{{end}}
	"{{.Module}}/internal/dac"
	"{{.Module}}/internal/domain"
)

// {{.Create.Method}}Input is what the {{.Create.Method}} scenario receives.
type {{.Create.Method}}Input struct {
{{- range .Create.Inputs}}
	{{.Name}} {{.Type}}
{{- end}}
{{- if .Create.Password}}
	Password string
{{- end}}
{{- if .Create.Current}}
	{{.Create.Current}} int64 // who sent the request
{{- end}}
}

// {{.Name}}Service runs the {{.Name}} scenarios.
type {{.Name}}Service struct {
	store dac.{{.Name}}Store
{{- range .Create.Deps}}
	{{.Var}} dac.{{.Target}}Store
{{- end}}
{{- if .Create.Tx}}
	tx dac.Transactor
{{- end}}
}

// New{{.Name}}Service returns a service that uses the given stores.
func New{{.Name}}Service(store dac.{{.Name}}Store{{range .Create.Deps}}, {{.Var}} dac.{{.Target}}Store{{end}}{{if .Create.Tx}}, tx dac.Transactor{{end}}) *{{.Name}}Service {
	return &{{.Name}}Service{store: store{{range .Create.Deps}}, {{.Var}}: {{.Var}}{{end}}{{if .Create.Tx}}, tx: tx{{end}}}
}
{{if .Create.Tx}}
// {{.Create.Method}} runs the whole scenario in one transaction.
func (s *{{.Name}}Service) {{.Create.Method}}(ctx context.Context, in {{.Create.Method}}Input) (domain.{{.Name}}, error) {
	var record domain.{{.Name}}
	err := s.tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		record, err = s.{{.Create.Inner}}(ctx, in)
		return err
	})
	return record, err
}
{{end}}
// {{if .Create.Tx}}{{.Create.Inner}}{{else}}{{.Create.Method}}{{end}} checks the input and saves a new record.
func (s *{{.Name}}Service) {{if .Create.Tx}}{{.Create.Inner}}{{else}}{{.Create.Method}}{{end}}(ctx context.Context, in {{.Create.Method}}Input) (domain.{{.Name}}, error) {
	record := domain.{{.Name}}{
{{- range .Create.Inputs}}
		{{.Name}}: in.{{.Name}},
{{- end}}
	}
{{- with .Create.Check}}
	if linked, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}}); err != nil {
		return record, err
	} else if linked {{.Fails}} {
		return record, domain.Conflict({{printf "%q" .Message}})
	}
{{- end}}
{{range .Create.Uniques}}
{{- if .Optional}}
	if in.{{.Name}} != nil {
		taken, err := s.store.{{.Name}}Exists(ctx, *in.{{.Name}})
		if err != nil {
			return record, err
		}
		if taken {
			return record, domain.Conflict("{{.Message}}")
		}
	}
{{- else}}
	if taken, err := s.store.{{.Name}}Exists(ctx, in.{{.Name}}); err != nil {
		return record, err
	} else if taken {
		return record, domain.Conflict("{{.Message}}")
	}
{{- end}}
{{end}}
{{- range .Create.Links}}
{{- if .Optional}}
	if in.{{.Name}} != nil {
		found, err := s.{{.Dep}}.Exists(ctx, *in.{{.Name}})
		if err != nil {
			return record, err
		}
		if !found {
			return record, domain.Missing("{{.Message}}")
		}
	}
{{- else}}
	if found, err := s.{{.Dep}}.Exists(ctx, in.{{.Name}}); err != nil {
		return record, err
	} else if !found {
		return record, domain.Missing("{{.Message}}")
	}
{{- end}}
{{end}}
{{- if .Create.Password}}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return record, err
	}
{{- end}}
	if err := s.store.Create(ctx, &record{{if .Create.Password}}, string(hash){{end}}); err != nil {
		return record, err
	}
{{- range .Create.Adds}}
	if err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}}, record.ID); err != nil {
		return record, err
	}
{{- end}}
	return record, nil
}
{{end}}

{{define "handler"}}// Package handler turns HTTP requests into service calls.
package handler

import (
	"net/http"
{{- if .DomainDates}}
	"time"
{{- end}}

	"{{.Module}}/internal/service"
)

// {{.Create.Method}}Request is the JSON the caller sends.
type {{.Create.Method}}Request struct {
{{- range .Create.Inputs}}
	{{.Name}} {{.Raw}} ~json:"{{.JSON}}"~
{{- end}}
{{- if .Create.Password}}
	Password string ~json:"{{.Create.Password}}"~
{{- end}}
}

// input checks the request and converts it for the service.
func (r {{.Create.Method}}Request) input() (in service.{{.Create.Method}}Input, problems []string) {
{{- range .Create.Inputs}}
{{- if .IsText}}
{{- if .Optional}}
	if r.{{.Name}} != nil {
		problems = append(problems, checkText("{{.JSON}}", *r.{{.Name}}, {{.AtLeast}}, {{.AtMost}}, {{eq .Kind "email"}})...)
		in.{{.Name}} = r.{{.Name}}
	}
{{- else}}
	if r.{{.Name}} == "" {
		problems = append(problems, "{{.JSON}} is required")
	} else {
		problems = append(problems, checkText("{{.JSON}}", r.{{.Name}}, {{.AtLeast}}, {{.AtMost}}, {{eq .Kind "email"}})...)
	}
	in.{{.Name}} = r.{{.Name}}
{{- end}}
{{- else if eq .Kind "date"}}
{{- if .Optional}}
	if r.{{.Name}} != nil {
		if value, err := time.Parse(time.DateOnly, *r.{{.Name}}); err != nil {
			problems = append(problems, "{{.JSON}} must be a date like 2026-01-31")
		} else {
			in.{{.Name}} = &value
		}
	}
{{- else}}
	if value, err := time.Parse(time.DateOnly, r.{{.Name}}); err != nil {
		problems = append(problems, "{{.JSON}} must be a date like 2026-01-31")
	} else {
		in.{{.Name}} = value
	}
{{- end}}
{{- else}}
{{- if .Optional}}
	in.{{.Name}} = r.{{.Name}}
{{- else}}
	if r.{{.Name}} == nil {
		problems = append(problems, "{{.JSON}} is required")
	} else {
		in.{{.Name}} = *r.{{.Name}}
	}
{{- end}}
{{- end}}
{{- end}}
{{- with .Create.Password}}
	problems = append(problems, checkPassword("{{.}}", r.Password)...)
	in.Password = r.Password
{{- end}}
	return in, problems
}

// {{.Create.Method}}Response is the JSON sent back.
type {{.Create.Method}}Response struct {
	ID int64 ~json:"id"~
{{- range .Create.Inputs}}
	{{.Name}} {{if eq .Kind "date"}}{{if .Optional}}*{{end}}string{{else}}{{.Type}}{{end}} ~json:"{{.JSON}}"~
{{- end}}
}

// {{.Create.Method}} handles POST {{.Create.Path}}.
func {{.Create.Method}}(s *service.{{.Name}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request {{.Create.Method}}Request
		if !read(w, r, &request) {
			return
		}
		in, problems := request.input()
		if len(problems) > 0 {
			reply(w, http.StatusBadRequest, map[string][]string{"errors": problems})
			return
		}
{{- with .Create.Current}}
		in.{{.}} = signedIn(r)
{{- end}}
		record, err := s.{{.Create.Method}}(r.Context(), in)
		if err != nil {
			fail(w, err)
			return
		}
		response := {{.Create.Method}}Response{
			ID: record.ID,
{{- range .Create.Inputs}}
{{- if ne .Kind "date"}}
			{{.Name}}: record.{{.Name}},
{{- else if not .Optional}}
			{{.Name}}: record.{{.Name}}.Format(time.DateOnly),
{{- end}}
{{- end}}
		}
{{- range .Create.Inputs}}
{{- if and (eq .Kind "date") .Optional}}
		if record.{{.Name}} != nil {
			value := record.{{.Name}}.Format(time.DateOnly)
			response.{{.Name}} = &value
		}
{{- end}}
{{- end}}
		reply(w, http.StatusCreated, response)
	}
}
{{end}}

{{define "respond"}}package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"unicode/utf8"

	"{{.Module}}/internal/domain"
)

// read decodes the JSON body. It replies itself when the body is bad.
func read(w http.ResponseWriter, r *http.Request, into any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		reply(w, http.StatusBadRequest, map[string][]string{"errors": {"invalid JSON: " + err.Error()}})
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Print(err)
	}
}

// fail turns a service error into a status code.
func fail(w http.ResponseWriter, err error) {
	var conflict domain.Conflict
	var missing domain.Missing
	status, message := http.StatusInternalServerError, "something went wrong"
	switch {
	case errors.As(err, &conflict):
		status, message = http.StatusConflict, conflict.Error()
	case errors.As(err, &missing):
		status, message = http.StatusUnprocessableEntity, missing.Error()
	default:
		log.Print(err)
	}
	reply(w, status, map[string][]string{"errors": {message}})
}

// checkPassword keeps passwords long enough and within what bcrypt reads.
func checkPassword(name, value string) []string {
	switch {
	case value == "":
		return []string{name + " is required"}
	case utf8.RuneCountInString(value) < 8:
		return []string{name + " needs at least 8 characters"}
	case len(value) > 72:
		return []string{name + " allows at most 72 bytes"}
	}
	return nil
}

// checkText applies the limits from the entity file. Zero means no limit.
func checkText(name, value string, atLeast, atMost int, email bool) []string {
	var problems []string
	length := utf8.RuneCountInString(value)
	if atLeast > 0 && length < atLeast {
		problems = append(problems, fmt.Sprintf("%s needs at least %d characters", name, atLeast))
	}
	if atMost > 0 && length > atMost {
		problems = append(problems, fmt.Sprintf("%s allows at most %d characters", name, atMost))
	}
	if email {
		if address, err := mail.ParseAddress(value); err != nil || address.Address != value {
			problems = append(problems, name+" must be an email address")
		}
	}
	return problems
}
{{end}}

{{define "dac-auth"}}package dac

import (
	"context"
	"time"
)

// SignInStore keeps the sessions. It only ever sees a token's hash.
type SignInStore interface {
	Start(ctx context.Context, tokenHash []byte, id int64, expires time.Time) error
	Find(ctx context.Context, tokenHash []byte) (id int64, found bool, err error)
	End(ctx context.Context, tokenHash []byte) error
}
{{end}}

{{define "dal-auth"}}package dal

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SignInStore reads and writes the kahn_sessions table.
type SignInStore struct {
	db *pgxpool.Pool
}

// NewSignInStore returns a store that uses the given pool.
func NewSignInStore(db *pgxpool.Pool) *SignInStore {
	return &SignInStore{db: db}
}

// Start saves a new session.
func (s *SignInStore) Start(ctx context.Context, tokenHash []byte, id int64, expires time.Time) error {
	_, err := conn(ctx, s.db).Exec(ctx,
		~INSERT INTO kahn_sessions (token_hash, {{.SignIn.Column}}, expires_at) VALUES ($1, $2, $3)~,
		tokenHash, id, expires)
	return err
}

// Find returns who owns a session that has not expired.
func (s *SignInStore) Find(ctx context.Context, tokenHash []byte) (int64, bool, error) {
	var id int64
	err := conn(ctx, s.db).QueryRow(ctx,
		~SELECT {{.SignIn.Column}} FROM kahn_sessions WHERE token_hash = $1 AND expires_at > now()~,
		tokenHash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// End deletes a session.
func (s *SignInStore) End(ctx context.Context, tokenHash []byte) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~DELETE FROM kahn_sessions WHERE token_hash = $1~, tokenHash)
	return err
}
{{end}}

{{define "service-auth"}}package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"time"

	"golang.org/x/crypto/bcrypt"

	"{{.Module}}/internal/dac"
)

// SessionLife is how long a sign-in lasts.
const SessionLife = 30 * 24 * time.Hour

// Unknown accounts are compared with this, so both answers take as long.
var noAccount, _ = bcrypt.GenerateFromPassword([]byte("no such account"), bcrypt.DefaultCost)

// SignInService starts, finds and ends sessions.
type SignInService struct {
	accounts dac.{{.SignIn.Name}}Store
	sessions dac.SignInStore
}

// NewSignInService returns a service that uses the given stores.
func NewSignInService(accounts dac.{{.SignIn.Name}}Store, sessions dac.SignInStore) *SignInService {
	return &SignInService{accounts: accounts, sessions: sessions}
}

// SignIn returns a session token when the password is right.
func (s *SignInService) SignIn(ctx context.Context, value, password string) (string, bool, error) {
	id, hash, found, err := s.accounts.Credentials(ctx, value)
	if err != nil {
		return "", false, err
	}
	if !found {
		hash = string(noAccount)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || !found {
		return "", false, nil
	}
	token := rand.Text()
	if err := s.sessions.Start(ctx, hashToken(token), id, time.Now().Add(SessionLife)); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// Find returns who a token belongs to.
func (s *SignInService) Find(ctx context.Context, token string) (int64, bool, error) {
	return s.sessions.Find(ctx, hashToken(token))
}

// SignOut ends a session.
func (s *SignInService) SignOut(ctx context.Context, token string) error {
	return s.sessions.End(ctx, hashToken(token))
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
{{end}}

{{define "handler-auth"}}package handler

import (
	"context"
	"net/http"

	"{{.Module}}/internal/service"
)

const sessionCookie = "session"

type signedInKey struct{}

// signInRequest is the JSON sent to log in.
type signInRequest struct {
	Value    string ~json:"{{.SignIn.Field}}"~
	Password string ~json:"password"~
}

// SignIn handles POST /login.
func SignIn(s *service.SignInService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request signInRequest
		if !read(w, r, &request) {
			return
		}
		token, ok, err := s.SignIn(r.Context(), request.Value, request.Password)
		if err != nil {
			fail(w, err)
			return
		}
		if !ok {
			reply(w, http.StatusUnauthorized, map[string][]string{"errors": {"wrong {{.SignIn.Field}} or password"}})
			return
		}
		setSession(w, token, int(service.SessionLife.Seconds()))
		w.WriteHeader(http.StatusNoContent)
	}
}

// SignOut handles POST /logout.
func SignOut(s *service.SignInService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			if err := s.SignOut(r.Context(), cookie.Value); err != nil {
				fail(w, err)
				return
			}
		}
		setSession(w, "", -1)
		w.WriteHeader(http.StatusNoContent)
	}
}

func setSession(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// RequireSignIn rejects requests that have no live session.
func RequireSignIn(s *service.SignInService, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			id, found, err := s.Find(r.Context(), cookie.Value)
			if err != nil {
				fail(w, err)
				return
			}
			if found {
				next(w, r.WithContext(context.WithValue(r.Context(), signedInKey{}, id)))
				return
			}
		}
		reply(w, http.StatusUnauthorized, map[string][]string{"errors": {"sign in first"}})
	}
}

// signedIn returns who sent the request. Use it only behind RequireSignIn.
func signedIn(r *http.Request) int64 {
	id, _ := r.Context().Value(signedInKey{}).(int64)
	return id
}
{{end}}

{{define "main"}}// Command app serves the scenarios. "app migrate" updates the database.
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"{{.Module}}/db/migrations"
	"{{.Module}}/internal/dal"
	"{{.Module}}/internal/handler"
	"{{.Module}}/internal/service"
)

func main() {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("set DATABASE_URL to your PostgreSQL connection string")
	}
	if len(os.Args) > 1 {
		if os.Args[1] != "migrate" {
			log.Fatalf("unknown command %q", os.Args[1])
		}
		if err := migrate(url); err != nil {
			log.Fatal(err)
		}
		return
	}

	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

{{range .Stores}}
	{{.Var}} := dal.New{{.Name}}Store(db)
{{- end}}
{{- if .Tx}}
	transactor := dal.NewTransactor(db)
{{- end}}
{{- with .SignIn}}
	signIn := service.NewSignInService({{.Var}}, dal.NewSignInStore(db))
{{- end}}

	mux := http.NewServeMux()
{{- if .SignIn}}
	mux.HandleFunc("POST /login", handler.SignIn(signIn))
	mux.HandleFunc("POST /logout", handler.SignOut(signIn))
{{- end}}
{{- range .Stores}}
{{- if .Create}}
	mux.HandleFunc("POST {{.Create.Path}}", {{if .Create.Current}}handler.RequireSignIn(signIn, {{end}}handler.{{.Create.Method}}(
		service.New{{.Name}}Service({{.Var}}{{range .Create.Deps}}, {{.Var}}{{end}}{{if .Create.Tx}}, transactor{{end}}))){{if .Create.Current}}){{end}}
{{- end}}
{{- end}}

	address := os.Getenv("ADDR")
	if address == "" {
		address = "localhost:8080"
	}
	// Refuse requests that another website makes a browser send.
	protected := http.NewCrossOriginProtection().Handler(mux)
	server := &http.Server{Addr: address, Handler: protected, ReadHeaderTimeout: 5 * time.Second}
	log.Print("listening on ", address)
	log.Fatal(server.ListenAndServe())
}

// migrate applies the SQL files that are built into the program.
func migrate(url string) error {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(migrations.Files)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(db, ".")
}
{{end}}
`)
