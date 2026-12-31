package generate

import (
	"fmt"
	"strconv"
	"strings"

	"vof/internal/model"
)

// enrolData is what the layers of an "add a person" request need.
type enrolData struct {
	Module, Method, File, Path string
	Word, Key                  string // user, userId
	FieldKey, FieldName        string // newRole, NewRole; empty when fixed
	Allowed                    []string
	Most                       int
	Value                      string // the Go expression stored
	Lock, Group, Person, Save  string
	Questions                  []question
	Steps                      []enrolStep
}

// enrolStep is one check of the service, or the read of the person.
type enrolStep struct {
	Read    bool
	Options []ask  // passing any one is enough
	Test    string // a Go condition that refuses
	Kind    string
	Message string
}

func enrolOf(m *model.Model, module string, e *model.Enrolment) *enrolData {
	me := m.SignIn
	table, link, column := ident(me.Plural), snake(e.Link.Name)+"_id", ident(e.Field.Name)
	d := &enrolData{Module: module, Method: exported(e.Name), File: snake(e.Name),
		Path: "/" + e.Link.Name + "/" + me.Plural,
		Word: words(me.Name), Key: lower(me.Name + "-id"), Value: strconv.Quote(e.Value),
		// One order for both rows, so two requests cannot block each other.
		Lock:   fmt.Sprintf("SELECT id FROM %s WHERE id IN ($1, $2) ORDER BY id FOR UPDATE", table),
		Group:  fmt.Sprintf("SELECT %s FROM %s WHERE id = $1", link, table),
		Person: fmt.Sprintf("SELECT %s, COALESCE(%s::text, '') FROM %s WHERE id = $1", link, column, table),
		Save: fmt.Sprintf("UPDATE %s SET %s = (SELECT %s FROM %s WHERE id = $2), %s = $3 WHERE id = $1",
			table, link, link, table, column),
	}
	if e.Param {
		d.FieldKey, d.FieldName = lower("new-"+e.Sent), exported("new-"+e.Sent)
		d.Value = "in." + d.FieldName
		d.Allowed = e.Field.Values
		if e.Field.AtMost != nil {
			d.Most = *e.Field.AtMost
		}
	}

	read := false
	for i, c := range e.Checks {
		var pieces []string
		for _, part := range c.Message {
			if part.Param != "" {
				pieces = append(pieces, "in."+d.FieldName)
				continue
			}
			pieces = append(pieces, strconv.Quote(part.Text))
		}
		s := enrolStep{Kind: "domain.Conflict", Message: strings.Join(pieces, " + ")}
		switch caller := c.Caller; {
		case caller == nil:
			if !read {
				d.Steps, read = append(d.Steps, enrolStep{Read: true}), true
			}
			switch {
			case c.Free && c.Same:
				s.Test = "theirs != nil && (mine == nil || *theirs != *mine)"
			case c.Free:
				s.Test = "theirs != nil"
			default:
				value := strconv.Quote(c.Value)
				if c.Param {
					value = "in." + d.FieldName
				}
				s.Test = "theirs != nil && mine != nil && *theirs == *mine && held == " + value
			}
		case len(caller.Holds) > 0:
			s.Kind = "domain.Forbidden"
			for j, h := range caller.Holds {
				method, query := valueQuestion(&store{Table: table}, h)
				name := fmt.Sprintf("Caller%d_%d%s", i+1, j+1, method)
				d.Questions = append(d.Questions, question{Name: name, Params: "caller int64, value string",
					Args: "caller, value", Query: query})
				s.Options = append(s.Options, ask{fmt.Sprintf("s.store.%s(ctx, in.Caller, %q)", name, h.Value), h.Nobody})
			}
		default:
			name := fmt.Sprintf("Caller%dLinked", i+1)
			d.Questions = append(d.Questions, question{Name: name, Params: "caller int64", Args: "caller",
				Query: fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1 AND %s_id IS NOT NULL)",
					table, snake(caller.Mine.Name))})
			s.Options = []ask{{fmt.Sprintf("s.store.%s(ctx, in.Caller)", name), caller.Absent}}
		}
		d.Steps = append(d.Steps, s)
	}
	return d
}

var enrolSource = replaceTildes(`
{{define "enrol-dac"}}package dac

import "context"

// {{.Method}}Store is the data the request needs.
type {{.Method}}Store interface {
	Lock(ctx context.Context, person, caller int64) error
	Group(ctx context.Context, caller int64) (*int64, error)
	Person(ctx context.Context, person int64) (group *int64, value string, found bool, err error)
{{- range .Questions}}
	{{.Name}}(ctx context.Context, {{.Params}}) (bool, error)
{{- end}}
	Save(ctx context.Context, person, caller int64, value string) error
}
{{end}}

{{define "enrol-dal"}}package dal

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// {{.Method}}Store runs the queries in PostgreSQL.
type {{.Method}}Store struct {
	db *pgxpool.Pool
}

// New{{.Method}}Store returns a store on this pool.
func New{{.Method}}Store(db *pgxpool.Pool) *{{.Method}}Store {
	return &{{.Method}}Store{db: db}
}

// Lock holds both rows until the request is done.
func (s *{{.Method}}Store) Lock(ctx context.Context, person, caller int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Lock}}~, person, caller)
	return err
}

// Group reads the caller's link.
func (s *{{.Method}}Store) Group(ctx context.Context, caller int64) (*int64, error) {
	var group *int64
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Group}}~, caller).Scan(&group)
	return group, err
}

// Person reads the link and value of the one named.
func (s *{{.Method}}Store) Person(ctx context.Context, person int64) (group *int64, value string, found bool, err error) {
	err = conn(ctx, s.db).QueryRow(ctx, ~{{.Person}}~, person).Scan(&group, &value)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", false, nil
	}
	return group, value, err == nil, err
}
{{range .Questions}}
// {{.Name}} answers one check.
func (s *{{$.Method}}Store) {{.Name}}(ctx context.Context, {{.Params}}) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, {{.Args}}).Scan(&found)
	return found, err
}
{{end}}
// Save gives the person the caller's group, and the value.
func (s *{{.Method}}Store) Save(ctx context.Context, person, caller int64, value string) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Save}}~, person, caller, value)
	return err
}
{{end}}

{{define "enrol-service"}}package service

import (
	"context"

	"{{.Module}}/internal/dac"
	"{{.Module}}/internal/domain"
)

// {{.Method}}Input is what the request says.
type {{.Method}}Input struct {
	Person, Caller int64
{{- if .FieldName}}
	{{.FieldName}} string
{{- end}}
}

// {{.Method}}Service runs the request.
type {{.Method}}Service struct {
	store dac.{{.Method}}Store
	tx    dac.Transactor
}

// New{{.Method}}Service returns the service.
func New{{.Method}}Service(store dac.{{.Method}}Store, tx dac.Transactor) *{{.Method}}Service {
	return &{{.Method}}Service{store: store, tx: tx}
}

// {{.Method}} runs the whole scenario in one transaction.
func (s *{{.Method}}Service) {{.Method}}(ctx context.Context, in {{.Method}}Input) error {
	return s.tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.store.Lock(ctx, in.Person, in.Caller); err != nil {
			return err
		}
{{- range .Steps}}
{{- if .Read}}
		mine, err := s.store.Group(ctx, in.Caller)
		if err != nil {
			return err
		}
		theirs, held, found, err := s.store.Person(ctx, in.Person)
		if err != nil {
			return err
		}
		if !found {
			return domain.Missing("the {{$.Word}} does not exist")
		}
		_, _, _ = mine, theirs, held
{{- else if .Options}}
		{
			ok, err := {{(index .Options 0).Call}}
			if err != nil {
				return err
			}
			allowed := {{if (index .Options 0).Not}}!{{end}}ok
{{- range slice .Options 1}}
			if !allowed {
				ok, err = {{.Call}}
				if err != nil {
					return err
				}
				allowed = {{if .Not}}!{{end}}ok
			}
{{- end}}
			if !allowed {
				return {{.Kind}}({{.Message}})
			}
		}
{{- else}}
		if {{.Test}} {
			return {{.Kind}}({{.Message}})
		}
{{- end}}
{{- end}}
		return s.store.Save(ctx, in.Person, in.Caller, {{.Value}})
	})
}
{{end}}

{{define "enrol-handler"}}package handler

import (
	"net/http"

	"{{.Module}}/internal/service"
)

// {{.Method}}Request is the JSON the caller sends.
type {{.Method}}Request struct {
	Person *int64 ~json:"{{.Key}}"~
{{- if .FieldName}}
	{{.FieldName}} *string ~json:"{{.FieldKey}}"~
{{- end}}
}

// {{.Method}} handles POST {{.Path}}.
func {{.Method}}(s *service.{{.Method}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request {{.Method}}Request
		if !read(w, r, &request) {
			return
		}
		var problems []string
		if request.Person == nil {
			problems = append(problems, "{{.Key}} is required")
		}
{{- if .FieldName}}
		switch {
		case request.{{.FieldName}} == nil:
			problems = append(problems, "{{.FieldKey}} is required")
{{- if .Allowed}}
		default:
			switch *request.{{.FieldName}} {
			case {{range $i, $v := .Allowed}}{{if $i}}, {{end}}{{printf "%q" $v}}{{end}}:
			default:
				problems = append(problems, "{{.FieldKey}} is not one of the values allowed")
			}
{{- else if .Most}}
		case len([]rune(*request.{{.FieldName}})) > {{.Most}}:
			problems = append(problems, "{{.FieldKey}} is too long")
{{- end}}
		}
{{- end}}
		if len(problems) > 0 {
			reply(w, http.StatusBadRequest, map[string][]string{"errors": problems})
			return
		}
		in := service.{{.Method}}Input{Person: *request.Person, Caller: signedIn(r)}
{{- if .FieldName}}
		in.{{.FieldName}} = *request.{{.FieldName}}
{{- end}}
		if err := s.{{.Method}}(r.Context(), in); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
{{end}}
`)
