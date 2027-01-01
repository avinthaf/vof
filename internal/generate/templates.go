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

// Forbidden means this caller is not allowed to do that.
type Forbidden string

func (f Forbidden) Error() string { return string(f) }

// NotFound means there is no record with that ID.
type NotFound string

func (n NotFound) Error() string { return string(n) }
{{end}}

{{define "dac"}}// Package dac holds the data access contracts.
package dac

import (
	"context"
{{- if .UniqueTimes}}
	"time"
{{- end}}
{{if or .Create .Update .Inserts .List}}
	"{{.Module}}/internal/domain"
{{end}})

// {{.Name}}Store is what the service needs from {{.Name}} storage.
type {{.Name}}Store interface {
{{- if .Create}}
	Create(ctx context.Context, record *domain.{{.Name}}{{if .Create.Password}}, passwordHash string{{end}}) error
{{- range .Create.Uniques}}
	{{.Name}}Exists(ctx context.Context, value {{.Type}}) (bool, error)
{{- end}}
{{- end}}
{{- if .SignIn}}
	Credentials(ctx context.Context, value string) (id int64, passwordHash string, found bool, err error)
{{- end}}
{{- range .Getters}}
	{{.Method}}(ctx context.Context, id int64) (*int64, error)
{{- end}}
{{- range .Texts}}
	{{.Method}}(ctx context.Context, id int64) (string, error)
{{- end}}
{{- range .Setters}}
	{{.Method}}(ctx context.Context, id, linked int64) error
{{- end}}
{{- template "member-contracts" .}}
{{- range .Pairs}}
	{{.Method}}(ctx context.Context, {{.Params}}) error
{{- end}}
{{- if .Exists}}
	Exists(ctx context.Context, id int64) (bool, error)
{{- end}}
{{- with .List}}
	{{.Method}}(ctx context.Context, owner int64, after *domain.Position, limit int{{if .Filtered}}, viewer int64{{end}}) ([]domain.{{$.Name}}, *domain.Position, error)
{{- end}}
{{- with .Update}}
	Find(ctx context.Context, id int64) (domain.{{$.Name}}, bool, error)
	Update(ctx context.Context, record *domain.{{$.Name}}) error
{{- range .Uniques}}
	{{.Name}}Taken(ctx context.Context, value {{.Type}}, id int64) (bool, error)
{{- end}}
{{- end}}
{{- if .Delete}}
	Lock(ctx context.Context, id int64) (bool, error)
	Delete(ctx context.Context, id int64) error
{{- end}}
}
{{- template "insert-contracts" .}}
{{end}}

{{define "insert-contracts"}}{{range .Inserts}}

// {{.Method}}Store is what {{.Key}} saves through.
type {{.Method}}Store interface {
	{{.Method}}Insert(ctx context.Context, record *domain.{{.Target}}) error
}{{end}}{{end}}

{{define "dal"}}// Package dal implements the data access contracts with PostgreSQL.
package dal

import (
{{- if or .Create .Update .SignIn .Getters .Texts .Setters .Delete .Exists .Inserts .Members .Values .Pairs}}
	"context"
{{- end}}
{{- if or .Create .Update .SignIn .Getters .Texts .Delete .PgErrors}}
	"errors"
{{- end}}
{{- if .UniqueTimes}}
	"time"
{{- end}}

{{if or .SignIn .Getters .Texts .Delete .Update}}	"github.com/jackc/pgx/v5"
{{end}}	"github.com/jackc/pgx/v5/pgxpool"
{{- if .PgErrors}}
	"github.com/jackc/pgx/v5/pgconn"

	"{{.Module}}/internal/domain"
{{- else if .Inserts}}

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
{{- range .Pairs}}

// {{.Method}} pairs two records, or changes what the pair holds.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, {{.Params}}) error {
{{- range .Queries}}
	if _, err := conn(ctx, s.db).Exec(ctx,
		{{printf "%q" .SQL}},
		{{.Args}}); err != nil {
		return err
	}
{{- end}}
	return nil
}
{{- end}}
{{with .Create}}
// Create saves the record and sets its ID.
func (s *{{$.Name}}Store) Create(ctx context.Context, record *domain.{{$.Name}}{{if .Password}}, passwordHash string{{end}}) error {
	err := conn(ctx, s.db).QueryRow(ctx,
		~{{if .Columns}}INSERT INTO {{$.Table}} ({{.Columns}}) VALUES ({{.Placeholders}}) RETURNING id{{else}}INSERT INTO {{$.Table}} DEFAULT VALUES RETURNING id{{end}}~,
{{- range .Args}}
		{{.}},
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
{{- range $.Rules}}
		case "{{.Constraint}}":
			return domain.Conflict({{printf "%q" .Message}})
{{- end}}
		}
	}
	return err
}
{{range .Uniques}}
// {{.Name}}Exists reports whether the value is already in use.
func (s *{{$.Name}}Store) {{.Name}}Exists(ctx context.Context, value {{.Type}}) (bool, error) {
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
// {{.Method}} reads a link{{if .Lock}} and locks the row until the request ends{{end}}.
// A missing record has no link.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id int64) (*int64, error) {
	var linked *int64
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id).Scan(&linked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return linked, err
}
{{end}}
{{- range .Texts}}
// {{.Method}} reads a value to show in a message.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id int64) (string, error) {
	var value string
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return value, err
}
{{end}}
{{- range .Setters}}
// {{.Method}} sets a link.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, id, linked int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Query}}~, id, linked)
{{- if .Rules}}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.ConstraintName {
{{- range .Rules}}
		case "{{.Constraint}}":
			return domain.Conflict({{printf "%q" .Message}})
{{- end}}
		}
	}
{{- end}}
	return err
}
{{end}}{{- template "member-queries" .}}{{- with .Update}}
// Find reads the record and holds it until the request ends.
func (s *{{$.Name}}Store) Find(ctx context.Context, id int64) (domain.{{$.Name}}, bool, error) {
	record := domain.{{$.Name}}{ID: id}
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id).Scan(
{{- range .Scan}}
		{{.}},
{{- end}}
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return record, false, nil
	}
	return record, err == nil, err
}

// Update saves every value of the record.
func (s *{{$.Name}}Store) Update(ctx context.Context, record *domain.{{$.Name}}) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Save}}~,
		record.ID,
{{- range .Args}}
		{{.}},
{{- end}}
	)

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
{{- range $.Rules}}
		case "{{.Constraint}}":
			return domain.Conflict({{printf "%q" .Message}})
{{- end}}
		}
	}
	return err
}
{{range .Uniques}}
// {{.Name}}Taken reports whether another record uses the value.
func (s *{{$.Name}}Store) {{.Name}}Taken(ctx context.Context, value {{.Type}}, id int64) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, value, id).Scan(&found)
	return found, err
}
{{end}}{{end}}
{{- range .Inserts}}
// {{.Method}}Insert saves the record that {{.Key}} creates.
func (s *{{$.Name}}Store) {{.Method}}Insert(ctx context.Context, record *domain.{{.Target}}) error {
	return conn(ctx, s.db).QueryRow(ctx, ~{{.Insert}}~,
{{- range .Fields}}
		record.{{.}},
{{- end}}
	).Scan(&record.ID)
}
{{end}}
{{- with .Delete}}
// Lock finds the record and holds it until the request ends.
func (s *{{$.Name}}Store) Lock(ctx context.Context, id int64) (bool, error) {
	var found int64
	err := conn(ctx, s.db).QueryRow(ctx, ~SELECT id FROM {{.Table}} WHERE id = $1 FOR UPDATE~, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Delete removes the record.
func (s *{{$.Name}}Store) Delete(ctx context.Context, id int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~DELETE FROM {{.Table}} WHERE id = $1~, id)
{{- if .Blockers}}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.ConstraintName {
{{- range .Blockers}}
		case "{{.Constraint}}":
			return domain.Conflict("{{.Message}}")
{{- end}}
		}
	}
{{- end}}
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
{{- if .Keeps}}
	"errors"
{{- end}}

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
{{- if .Keeps}}

	"{{.Module}}/internal/domain"
{{- end}}
)

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// conn returns the current transaction, or the pool when there is none.
func conn(ctx context.Context, pool *pgxpool.Pool) querier {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return {{if .Keeps}}kept{tx}{{else}}tx{{end}}
	}
	return {{if .Keeps}}kept{pool}{{else}}pool{{end}}
}
{{- if .Keeps}}

// kept words the refusals of rules the database keeps.
type kept struct{ querier }

func (k kept) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := k.querier.Exec(ctx, sql, args...)
	return tag, refusal(err)
}

func (k kept) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return keptRow{k.querier.QueryRow(ctx, sql, args...)}
}

type keptRow struct{ row pgx.Row }

func (r keptRow) Scan(dest ...any) error { return refusal(r.row.Scan(dest...)) }

func refusal(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.ConstraintName {
{{- range .Keeps}}
		case {{printf "%q" .Name}}:
			return domain.Conflict({{printf "%q" .Message}})
{{- end}}
		}
	}
	return err
}
{{- end}}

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
{{- if .Create}}
	"context"
{{- end}}
{{- if .InputTimes}}
	"time"
{{- end}}
{{- if and .Create .Triggers}}
	"encoding/json"
{{- end}}
{{if .Create}}{{if .Create.Password}}
	"golang.org/x/crypto/bcrypt"
{{end}}{{end}}
	"{{.Module}}/internal/dac"
{{- if .Create}}
	"{{.Module}}/internal/domain"
{{- end}}
)

{{with .Create}}
// {{.Method}}Input is what the {{.Method}} scenario receives.
type {{.Method}}Input struct {
{{- range .Inputs}}
	{{.Name}} {{.Type}}
{{- end}}
{{- range .Extra}}
	{{.Name}} {{.Type}}
{{- end}}
{{- if .Password}}
	Password string
{{- end}}
{{- if .Current}}
	{{.Current}} int64 // who sent the request
{{- end}}
}
{{end}}
// {{.Name}}Service runs the {{.Name}} scenarios.
type {{.Name}}Service struct {
	store dac.{{.Name}}Store
{{- range .Deps}}
	{{.Var}} dac.{{.Target}}Store
{{- end}}
{{- if .Tx}}
	tx dac.Transactor
{{- end}}
{{- if .Triggers}}
	outbox dac.OutboxStore
{{- end}}
}

// New{{.Name}}Service returns a service that uses the given stores.
func New{{.Name}}Service(store dac.{{.Name}}Store{{range .Deps}}, {{.Var}} dac.{{.Target}}Store{{end}}{{if .Tx}}, tx dac.Transactor{{end}}{{if .Triggers}}, outbox dac.OutboxStore{{end}}) *{{.Name}}Service {
	return &{{.Name}}Service{store: store{{range .Deps}}, {{.Var}}: {{.Var}}{{end}}{{if .Tx}}, tx: tx{{end}}{{if .Triggers}}, outbox: outbox{{end}}}
}
{{if .Create}}{{if .Create.Tx}}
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
{{- range .Create.Defaults}}
	record.{{.Name}} = {{.Value}}
{{- end}}
{{- range .Create.Checks}}
{{- if .Sent}}
	{{if .SentOptional}}if in.{{.Sent}} != nil {{end}}{
		theirs, err := s.{{.SentDep}}.{{.SentOf}}(ctx, {{if .SentOptional}}*{{end}}in.{{.Sent}})
		if err != nil {
			return record, err
		}
		mine, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}})
		if err != nil {
			return record, err
		}
		if mine == nil || theirs == nil || *mine != *theirs {
{{- range .Lookups}}
			{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}})
			if err != nil {
				return record, err
			}
{{- end}}
			return record, domain.Conflict({{.Message}})
		}
	}
{{- else}}
	if linked, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}}); err != nil {
		return record, err
	} else if linked {{.Fails}} {
{{- range .Lookups}}
		{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}})
		if err != nil {
			return record, err
		}
{{- end}}
		return record, domain.Conflict({{.Message}})
	}
{{- end}}
{{- end}}
{{- range .Create.Own}}
{{- if .Method}}
	if linked, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}}); err != nil {
		return record, err
	} else if linked != nil {
		record.{{.Name}} = {{if not .Optional}}*{{end}}linked
	}
{{- else}}
	record.{{.Name}} = {{if .Optional}}&{{end}}in.{{$.Create.Current}}
{{- end}}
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
{{- range .Create.Members}}
	{
		held, err := {{(index .Allow 0).Call}}
		if err != nil {
			return record, err
		}
		allowed := {{if (index .Allow 0).Not}}!{{end}}held
{{- range slice .Allow 1}}
		if !allowed {
			held, err = {{.Call}}
			if err != nil {
				return record, err
			}
			allowed = {{if .Not}}!{{end}}held
		}
{{- end}}
		if !allowed {
{{- range .Lookups}}
		{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, in.{{$.Create.Current}})
		if err != nil {
			return record, err
		}
{{- end}}
			return record, domain.Forbidden({{.Message}})
		}
	}
{{- end}}
{{- template "invariants" .Create.Invariants}}
{{- if .Create.Password}}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return record, err
	}
{{- end}}
	if err := s.store.Create(ctx, &record{{if .Create.Password}}, string(passwordHash){{end}}); err != nil {
		return record, err
	}
{{- range .Create.Code}}
	{{.}}
{{- end}}
{{- range .Create.Adds}}
	if err := s.{{.Dep}}.{{.Method}}(ctx, {{if .Value}}in.{{$.Create.Current}}, {{.Value}}{{else if .NewFirst}}record.ID, in.{{$.Create.Current}}{{else}}in.{{$.Create.Current}}, record.ID{{end}}); err != nil {
		return record, err
	}
{{- end}}
{{- range .Triggers}}
	// {{.Key}}: saved with the record, and handled later.
	if {{.When}} {
		var event domain.{{.Method}}Event
{{- range .Capture}}
		{{.}}
{{- end}}
		payload, err := json.Marshal(event)
		if err != nil {
			return record, err
		}
		if err := s.outbox.Add(ctx, "{{.Key}}", payload); err != nil {
			return record, err
		}
	}
{{- end}}
	return record, nil
}
{{end}}{{end}}

{{define "invariants"}}{{- range .}}
	// The row stays locked until saved, so it cannot move meanwhile.
	{{if .When}}if {{.When}} {{end}}{
{{- if .Holds}}
		held, err := s.{{.Dep}}.{{.Holds}}(ctx, {{.Want}}, {{.ID}}, {{printf "%q" .Value}})
		if err != nil {
			return record, err
		}
		if !held {
			return record, domain.Conflict({{printf "%q" .Message}})
		}
	}
{{- else}}
		theirs, err := s.{{.Dep}}.{{.Method}}(ctx, {{.ID}})
		if err != nil {
			return record, err
		}
		if theirs == nil || *theirs != {{.Want}} {
			return record, domain.Conflict({{printf "%q" .Message}})
		}
	}
{{- end}}
{{- end}}{{end}}

{{define "service-delete"}}package service

import (
	"context"

	"{{.Module}}/internal/domain"
)
{{with .Delete}}
// {{.Method}} runs the whole scenario in one transaction.
func (s *{{$.Name}}Service) {{.Method}}(ctx context.Context, id int64{{if .Current}}, {{.Current}} int64{{end}}) error {
	return s.tx.InTx(ctx, func(ctx context.Context) error {
		return s.{{.Inner}}(ctx, id{{if .Current}}, {{.Current}}{{end}})
	})
}

// {{.Inner}} checks the caller and removes the record.
func (s *{{$.Name}}Service) {{.Inner}}(ctx context.Context, id int64{{if .Current}}, {{.Current}} int64{{end}}) error {
	if found, err := s.store.Lock(ctx, id); err != nil {
		return err
	} else if !found {
		return domain.NotFound("there is no {{$.File}} with that ID")
	}
{{- $current := .Current}}
{{- range .Checks}}
{{- if .Record}}
	{
		theirs, err := s.store.{{.Record}}(ctx, id)
		if err != nil {
			return err
		}
{{- if .Self}}
		if theirs == nil || *theirs != {{$current}} {
{{- else}}
		mine, err := s.{{.Dep}}.{{.Method}}(ctx, {{$current}})
		if err != nil {
			return err
		}
		if mine == nil || theirs == nil || *mine != *theirs {
{{- end}}
{{- range .Lookups}}
			{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, {{$current}})
			if err != nil {
				return err
			}
{{- end}}
			return {{if .Self}}domain.Forbidden{{else}}domain.Conflict{{end}}({{.Message}})
		}
	}
{{- else}}
	if linked, err := s.{{.Dep}}.{{.Method}}(ctx, {{$current}}); err != nil {
		return err
	} else if linked {{.Fails}} {
{{- range .Lookups}}
		{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, {{$current}})
		if err != nil {
			return err
		}
{{- end}}
		return domain.Conflict({{.Message}})
	}
{{- end}}
{{- end}}
	return s.store.Delete(ctx, id)
}
{{end}}{{end}}

{{define "handler-delete"}}package handler

import (
	"net/http"
	"strconv"

	"{{.Module}}/internal/domain"
	"{{.Module}}/internal/service"
)
{{with .Delete}}
// {{.Method}} handles DELETE {{.Path}}.
func {{.Method}}(s *service.{{$.Name}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, domain.NotFound("there is no {{$.File}} with that ID"))
			return
		}
		if err := s.{{.Method}}(r.Context(), id{{if .Current}}, signedIn(r){{end}}); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
{{end}}{{end}}

{{define "handler"}}// Package handler turns HTTP requests into service calls.
package handler

import (
	"net/http"
{{- if .OutDates}}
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
{{- range .Create.Extra}}
	{{.Name}} {{.Raw}} ~json:"{{.JSON}}"~
{{- end}}
}

// input checks the request and converts it for the service.
func (r {{.Create.Method}}Request) input() (in service.{{.Create.Method}}Input, problems []string) {
{{- range .Create.Inputs}}
	if r.{{.Name}} == nil{{if .NotEmpty}} || *r.{{.Name}} == ""{{end}} {
{{- if not .Skippable}}
		problems = append(problems, "{{.JSON}} is required")
{{- else if .Default}}
		{{if .Optional}}value := {{.Default}}
		in.{{.Name}} = &value{{else}}in.{{.Name}} = {{.Default}}{{end}}
{{- end}}
	} else {
{{- if .IsText}}
		value := *r.{{.Name}}
		problems = append(problems, checkText("{{.JSON}}", value, {{.AtLeast}}, {{.AtMost}}, {{eq .Kind "email"}})...)
{{- else if eq .Kind "enums"}}
		value := *r.{{.Name}}
		problems = append(problems, checkOneOf("{{.JSON}}", value, {{.Choices}})...)
{{- else if eq .Kind "decimal"}}
		value := *r.{{.Name}}
		problems = append(problems, checkDecimal("{{.JSON}}", value)...)
{{- else if eq .Kind "datetime"}}
		value, err := time.Parse(time.RFC3339, *r.{{.Name}})
		if err != nil {
			problems = append(problems, "{{.JSON}} must be a time like 2026-01-31T14:30:00Z")
		}
{{- else if eq .Kind "date"}}
		value, err := time.Parse(time.DateOnly, *r.{{.Name}})
		if err != nil {
			problems = append(problems, "{{.JSON}} must be a date like 2026-01-31")
		}
{{- else if eq .Kind "time"}}
		value, ok := parseSpan(*r.{{.Name}})
		if !ok {
			problems = append(problems, "{{.JSON}} must be days:hours:minutes, like 02:04:30")
		}
{{- else}}
		value := *r.{{.Name}}
{{- end}}
		in.{{.Name}} = {{if .Optional}}&{{end}}value
	}
{{- end}}
{{- range .Create.Extra}}
	if r.{{.Name}} != nil {
		value := *r.{{.Name}}
{{- if .IsText}}
		problems = append(problems, checkText("{{.JSON}}", value, {{.AtLeast}}, {{.AtMost}}, false)...)
{{- else if eq .Kind "enums"}}
		problems = append(problems, checkOneOf("{{.JSON}}", value, {{.Choices}})...)
{{- end}}
		in.{{.Name}} = &value
	}
{{- end}}
{{- range .Create.Musts}}
	{{.}}
{{- end}}
{{- with .Create.Password}}
	problems = append(problems, checkPassword("{{.}}", r.Password)...)
	in.Password = r.Password
{{- end}}
	return in, problems
}

{{template "response-type" .Create}}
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
{{template "response-value" .Create}}
		reply(w, http.StatusCreated, response)
	}
}
{{end}}

{{define "response-type"}}// {{.Method}}Response is the JSON sent back.
type {{.Method}}Response struct {
	ID int64 ~json:"id"~
{{- range .Outputs}}
	{{.Name}} {{.Sent}} ~json:"{{.JSON}}"~
{{- end}}
}
{{end}}

{{define "response-value"}}		response := {{.Method}}Response{
			ID: record.ID,
{{- range .Outputs}}
{{- if not .Formatted}}
			{{.Name}}: record.{{.Name}},
{{- else if not .Optional}}
			{{.Name}}: {{.Format (print "record." .Name)}},
{{- end}}
{{- end}}
		}
{{- range .Outputs}}
{{- if and .Optional .Formatted}}
		if record.{{.Name}} != nil {
			value := {{if eq .Kind "time"}}{{.Format (print "*record." .Name)}}{{else}}{{.Format (print "record." .Name)}}{{end}}
			response.{{.Name}} = &value
		}
{{- end}}
{{- end}}{{end}}

{{define "service-change"}}package service

// Change is one value an update may carry. Set is false when it was not sent.
type Change[T any] struct {
	Set   bool
	Value T
}
{{end}}

{{define "handler-change"}}package handler

import "encoding/json"

// optional tells a missing key apart from a null value.
type optional[T any] struct {
	Set   bool
	Value *T
}

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	return json.Unmarshal(data, &o.Value)
}
{{end}}

{{define "service-update"}}package service

import (
	"context"
{{- if .Triggers}}
	"encoding/json"
{{- end}}
{{- if .Update.Times}}
	"time"
{{- end}}

	"{{.Module}}/internal/domain"
)
{{with .Update}}
// {{.Method}}Input holds only what the caller wants to change.
type {{.Method}}Input struct {
{{- range .Fields}}
	{{.Name}} Change[{{.Type}}]
{{- end}}
{{- range .Extra}}
	{{.Name}} {{.Type}}
{{- end}}
}

// {{.Method}} runs the whole scenario in one transaction.
func (s *{{$.Name}}Service) {{.Method}}(ctx context.Context, id int64, in {{.Method}}Input{{if .Current}}, {{.Current}} int64{{end}}) (domain.{{$.Name}}, error) {
	var record domain.{{$.Name}}
	err := s.tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		record, err = s.{{.Inner}}(ctx, id, in{{if .Current}}, {{.Current}}{{end}})
		return err
	})
	return record, err
}

// {{.Inner}} checks what the caller may change, then saves it.
func (s *{{$.Name}}Service) {{.Inner}}(ctx context.Context, id int64, in {{.Method}}Input{{if .Current}}, {{.Current}} int64{{end}}) (domain.{{$.Name}}, error) {
	record, found, err := s.store.Find(ctx, id)
	if err != nil {
		return record, err
	}
	if !found {
		return record, domain.NotFound("there is no {{$.File}} with that ID")
	}

	// Each grant that passes adds the names the caller may change.
	allowed := map[string]bool{}
	granted := false
	var denied error // why the first failing grant failed
	var limited error = domain.Forbidden("you cannot change these values")
{{- range .Grants}}
	// {{.Label}}
	{
		var failed error
{{- range .Checks}}
		{
			{{.Setup}}
{{- range .Lookups}}
			{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, {{$.Update.Current}})
			if err != nil {
				return record, err
			}
{{- end}}
			problem := {{.Error}}
{{- if .First}}
			first := problem
{{- end}}
			if !passed && failed == nil {
				failed = problem
			}
{{- if .First}}
			if passed {
				limited = first
			}
{{- end}}
		}
{{- end}}
		if failed == nil {
			granted = true
			for _, name := range []string{ {{- .Names -}} } {
				allowed[name] = true
			}
		} else if denied == nil {
			denied = failed
		}
	}
{{- end}}
	if !granted {
		return record, denied
	}
	for _, sent := range []struct {
		name string
		set  bool
	}{
{{- range .Fields}}
		{"{{.JSON}}", in.{{.Name}}.Set},
{{- end}}
{{- range .Extra}}
		{"{{.JSON}}", in.{{.Name}} != nil},
{{- end}}
	} {
		if sent.set && !allowed[sent.name] {
			return record, limited
		}
	}
{{- if $.Triggers}}
	before := record // to see what this request changes
{{- end}}
{{range .Fields}}
	if in.{{.Name}}.Set {
		record.{{.Name}} = in.{{.Name}}.Value
	}
{{- end}}
{{range .Uniques}}
{{- if .Optional}}
	if in.{{.Name}}.Set && record.{{.Name}} != nil {
		taken, err := s.store.{{.Name}}Taken(ctx, *record.{{.Name}}, id)
{{- else}}
	if in.{{.Name}}.Set {
		taken, err := s.store.{{.Name}}Taken(ctx, record.{{.Name}}, id)
{{- end}}
		if err != nil {
			return record, err
		}
		if taken {
			return record, domain.Conflict("{{.Message}}")
		}
	}
{{- end}}
{{- range .Links}}
	if in.{{.Name}}.Set{{if .Optional}} && record.{{.Name}} != nil{{end}} {
		found, err := s.{{.Dep}}.Exists(ctx, {{if .Optional}}*{{end}}record.{{.Name}})
		if err != nil {
			return record, err
		}
		if !found {
			return record, domain.Missing("{{.Message}}")
		}
	}
{{- end}}
{{- template "invariants" .Invariants}}
	if err := s.store.Update(ctx, &record); err != nil {
		return record, err
	}
{{- range .Code}}
	{{.}}
{{- end}}
{{- range $.Triggers}}
	// {{.Key}}: only a new value counts.
	if {{.When}} && {{.Changed}} {
		var event domain.{{.Method}}Event
{{- range .Capture}}
		{{.}}
{{- end}}
		payload, err := json.Marshal(event)
		if err != nil {
			return record, err
		}
		if err := s.outbox.Add(ctx, "{{.Key}}", payload); err != nil {
			return record, err
		}
	}
{{- end}}
	return record, nil
}
{{end}}{{end}}

{{define "handler-update"}}package handler

import (
	"net/http"
	"strconv"
{{- if .Update.Dates}}
	"time"
{{- end}}

	"{{.Module}}/internal/domain"
	"{{.Module}}/internal/service"
)
{{with .Update}}
// {{.Method}}Request is the JSON the caller sends. Every key may be left out.
type {{.Method}}Request struct {
{{- range .Fields}}
	{{.Name}} optional[{{.Read}}] ~json:"{{.JSON}}"~
{{- end}}
{{- range .Extra}}
	{{.Name}} {{.Raw}} ~json:"{{.JSON}}"~
{{- end}}
}

// input checks the request and converts it for the service.
func (r {{.Method}}Request) input() (in service.{{.Method}}Input, problems []string) {
{{- range .Fields}}
	if r.{{.Name}}.Set {
		in.{{.Name}}.Set = true
		if r.{{.Name}}.Value == nil{{if and .IsText (not .Optional)}} || *r.{{.Name}}.Value == ""{{end}} {
{{- if not .Optional}}
			problems = append(problems, "{{.JSON}} cannot be empty")
{{- end}}
		} else {
{{- if .IsText}}
			value := *r.{{.Name}}.Value
			problems = append(problems, checkText("{{.JSON}}", value, {{.AtLeast}}, {{.AtMost}}, {{eq .Kind "email"}})...)
{{- else if eq .Kind "enums"}}
			value := *r.{{.Name}}.Value
			problems = append(problems, checkOneOf("{{.JSON}}", value, {{.Choices}})...)
{{- else if eq .Kind "decimal"}}
			value := *r.{{.Name}}.Value
			problems = append(problems, checkDecimal("{{.JSON}}", value)...)
{{- else if eq .Kind "datetime"}}
			value, err := time.Parse(time.RFC3339, *r.{{.Name}}.Value)
			if err != nil {
				problems = append(problems, "{{.JSON}} must be a time like 2026-01-31T14:30:00Z")
			}
{{- else if eq .Kind "date"}}
			value, err := time.Parse(time.DateOnly, *r.{{.Name}}.Value)
			if err != nil {
				problems = append(problems, "{{.JSON}} must be a date like 2026-01-31")
			}
{{- else if eq .Kind "time"}}
			value, ok := parseSpan(*r.{{.Name}}.Value)
			if !ok {
				problems = append(problems, "{{.JSON}} must be days:hours:minutes, like 02:04:30")
			}
{{- else}}
			value := *r.{{.Name}}.Value
{{- end}}
			in.{{.Name}}.Value = {{if .Optional}}&{{end}}value
		}
	}
{{- end}}
{{- range .Extra}}
	if r.{{.Name}} != nil {
		value := *r.{{.Name}}
{{- if .IsText}}
		problems = append(problems, checkText("{{.JSON}}", value, {{.AtLeast}}, {{.AtMost}}, false)...)
{{- else if eq .Kind "enums"}}
		problems = append(problems, checkOneOf("{{.JSON}}", value, {{.Choices}})...)
{{- end}}
		in.{{.Name}} = &value
	}
{{- end}}
{{- range .Musts}}
	{{.}}
{{- end}}
	return in, problems
}

{{template "response-type" .}}
// {{.Method}} handles PATCH {{.Path}}.
func {{.Method}}(s *service.{{$.Name}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, domain.NotFound("there is no {{$.File}} with that ID"))
			return
		}
		var request {{.Method}}Request
		if !read(w, r, &request) {
			return
		}
		in, problems := request.input()
		if len(problems) > 0 {
			reply(w, http.StatusBadRequest, map[string][]string{"errors": problems})
			return
		}
		record, err := s.{{.Method}}(r.Context(), id, in{{if .Current}}, signedIn(r){{end}})
		if err != nil {
			fail(w, err)
			return
		}
{{template "response-value" .}}
		reply(w, http.StatusOK, response)
	}
}
{{end}}{{end}}

{{define "respond"}}package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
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
	var forbidden domain.Forbidden
	var notFound domain.NotFound
{{- if .Lists}}
	var invalid domain.Invalid
{{- end}}
	status, message := http.StatusInternalServerError, "something went wrong"
	switch {
	case errors.As(err, &conflict):
		status, message = http.StatusConflict, conflict.Error()
	case errors.As(err, &forbidden):
		status, message = http.StatusForbidden, forbidden.Error()
	case errors.As(err, &notFound):
		status, message = http.StatusNotFound, notFound.Error()
{{- if .Lists}}
	case errors.As(err, &invalid):
		status, message = http.StatusBadRequest, invalid.Error()
{{- end}}
	case errors.As(err, &missing):
		status, message = http.StatusUnprocessableEntity, missing.Error()
	default:
		log.Print(err)
	}
	reply(w, status, map[string][]string{"errors": {message}})
}

// checkOneOf allows only the listed values.
func checkOneOf(name, value string, allowed ...string) []string {
	if slices.Contains(allowed, value) {
		return nil
	}
	return []string{name + " must be one of: " + strings.Join(allowed, ", ")}
}

var spanPattern = regexp.MustCompile(~^(\d{1,4}):([01]\d|2[0-3]):([0-5]\d)$~)

// parseSpan reads an amount of time written as days:hours:minutes.
func parseSpan(value string) (time.Duration, bool) {
	parts := spanPattern.FindStringSubmatch(value)
	if parts == nil {
		return 0, false
	}
	days, _ := strconv.Atoi(parts[1])
	hours, _ := strconv.Atoi(parts[2])
	minutes, _ := strconv.Atoi(parts[3])
	return time.Duration((days*24+hours)*60+minutes) * time.Minute, true
}

func formatSpan(span time.Duration) string {
	minutes := int(span / time.Minute)
	return fmt.Sprintf("%02d:%02d:%02d", minutes/(24*60), minutes/60%24, minutes%60)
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

// SignInStore reads and writes the vof_sessions table.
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
		~INSERT INTO vof_sessions (token_hash, {{.SignIn.Column}}, expires_at) VALUES ($1, $2, $3)~,
		tokenHash, id, expires)
	return err
}

// Find returns who owns a session that has not expired.
func (s *SignInStore) Find(ctx context.Context, tokenHash []byte) (int64, bool, error) {
	var id int64
	err := conn(ctx, s.db).QueryRow(ctx,
		~SELECT {{.SignIn.Column}} FROM vof_sessions WHERE token_hash = $1 AND expires_at > now()~,
		tokenHash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// End deletes a session.
func (s *SignInStore) End(ctx context.Context, tokenHash []byte) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~DELETE FROM vof_sessions WHERE token_hash = $1~, tokenHash)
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

{{- if .History}}

	"{{.Module}}/internal/domain"
{{- end}}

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
				ctx := context.WithValue(r.Context(), signedInKey{}, id)
{{- if .History}}
				ctx = domain.WithActor(ctx, id) // for the history
{{- end}}
				next(w, r.WithContext(ctx))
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

{{define "server"}}// Package server connects the layers and lists the routes.
package server

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"{{.Module}}/internal/dal"
	"{{.Module}}/internal/handler"
	"{{.Module}}/internal/service"
{{- if .Reactions}}
	"{{.Module}}/internal/worker"
{{- end}}
)

// New returns the app's routes. "run" keeps doing "when" work until stopped.
// "drain" does the waiting work once, which tests use.
func New(db *pgxpool.Pool) (routes http.Handler, run, drain func(context.Context)) {
	run = func(context.Context) {}
	drain = run
{{range .Stores}}
	{{.Var}} := dal.New{{.Name}}Store(db)
{{- end}}
{{- if .Tx}}
	transactor := dal.NewTransactor(db)
{{- end}}
{{- if .Reactions}}
	outbox := dal.NewOutboxStore(db)
	handlers := map[string]worker.Handler{
{{- range .Reactions}}
		"{{.Key}}": service.New{{.Method}}({{.Var}}{{range .Deps}}, {{.Var}}{{end}}).Handle,
{{- end}}
	}
	run = func(ctx context.Context) { worker.Run(ctx, outbox, transactor, handlers) }
	drain = func(ctx context.Context) { worker.Drain(ctx, outbox, transactor, handlers) }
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
		service.New{{.Name}}Service({{.Var}}{{range .Deps}}, {{.Var}}{{end}}{{if .Tx}}, transactor{{end}}{{if .Triggers}}, outbox{{end}}))){{if .Create.Current}}){{end}}
{{- end}}
{{- if .List}}
	mux.HandleFunc("GET {{.List.Path}}", handler.RequireSignIn(signIn, handler.{{.List.Method}}(
		service.New{{.Name}}Service({{.Var}}{{range .Deps}}, {{.Var}}{{end}}{{if .Tx}}, transactor{{end}}{{if .Triggers}}, outbox{{end}}))))
{{- end}}
{{- if .Update}}
	mux.HandleFunc("PATCH {{.Update.Path}}", {{if .Update.Current}}handler.RequireSignIn(signIn, {{end}}handler.{{.Update.Method}}(
		service.New{{.Name}}Service({{.Var}}{{range .Deps}}, {{.Var}}{{end}}{{if .Tx}}, transactor{{end}}{{if .Triggers}}, outbox{{end}}))){{if .Update.Current}}){{end}}
{{- end}}
{{- if .Delete}}
	mux.HandleFunc("DELETE {{.Delete.Path}}", {{if .Delete.Current}}handler.RequireSignIn(signIn, {{end}}handler.{{.Delete.Method}}(
		service.New{{.Name}}Service({{.Var}}{{range .Deps}}, {{.Var}}{{end}}{{if .Tx}}, transactor{{end}}{{if .Triggers}}, outbox{{end}}))){{if .Delete.Current}}){{end}}
{{- end}}
{{- end}}

{{- range .Singles}}
	mux.HandleFunc("GET {{.Path}}", handler.RequireSignIn(signIn, handler.{{.Method}}(
		service.New{{.Method}}Service(dal.New{{.Method}}Store(db)))))
{{- end}}
{{- range .Rosters}}
	mux.HandleFunc("GET {{.Path}}", handler.RequireSignIn(signIn, handler.{{.Method}}(
		service.New{{.Method}}Service(dal.New{{.Method}}Store(db)))))
{{- end}}
{{- range .Enrolments}}
	mux.HandleFunc("POST {{.Path}}", handler.RequireSignIn(signIn, handler.{{.Method}}(
		service.New{{.Method}}Service(dal.New{{.Method}}Store(db), transactor))))
{{- end}}
{{- range .Pairings}}
	mux.HandleFunc("POST {{.Path}}", handler.RequireSignIn(signIn, handler.{{.Method}}(
		service.New{{.Method}}Service(dal.New{{.Method}}Store(db), transactor))))
{{- end}}

	// Refuse requests that another website makes a browser send.
	return http.NewCrossOriginProtection().Handler(mux), run, drain
}
{{end}}
`)

// decimalTemplates are used only when a field is a decimal.
const decimalTemplates = `
{{define "handler-decimal"}}package handler

import "regexp"

// Up to 20 digits before the point, and 10 after.
var decimalPattern = regexp.MustCompile(~^-?(0|[1-9]\d{0,19})(\.\d{1,10})?$~)

func checkDecimal(name, value string) []string {
	if decimalPattern.MatchString(value) {
		return nil
	}
	return []string{name + " must be a number like 12.50"}
}
{{end}}

{{define "service-decimal"}}package service

import "math/big"

// sameDecimal reports that 1.5 and 1.50 are one number.
func sameDecimal(a, b string) bool {
	x, first := new(big.Rat).SetString(a)
	y, second := new(big.Rat).SetString(b)
	return first && second && x.Cmp(y) == 0
}

// sameDecimalText is sameDecimal for values that may be empty.
func sameDecimalText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return sameDecimal(*a, *b)
}
{{end}}
`
