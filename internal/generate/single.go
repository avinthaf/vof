package generate

import (
	"fmt"
	"strconv"
	"strings"

	"vof/internal/model"
)

// singleData is what the four layers of "get ... by id" need.
type singleData struct {
	Module, Method, File, Path, Label string
	Name, Word                        string // Board, board
	Query                             string
	Scan                              []string
	Outputs                           []input
	Dates                             bool
	Questions                         []question
	Steps                             []step
	// Early reads the record first, because a check follows its link.
	Early  bool
	Hidden string // the message for a record that isn't there
}

func singleOf(m *model.Model, module string, s *model.Single) *singleData {
	e := s.Entity
	d := &singleData{Module: module, Method: exported(s.Name), File: snake(s.Name), Label: s.Label,
		Path: "/" + e.Plural + "/{id}", Name: exported(e.Name), Word: words(e.Name)}
	columns := []string{"id"}
	add := func(column string, stored input) {
		columns = append(columns, column)
		d.Scan = append(d.Scan, "&record."+stored.Name)
		d.Outputs = append(d.Outputs, stored)
		d.Dates = d.Dates || stored.Kind == "date" || stored.Kind == "datetime"
	}
	for _, f := range shown(e.Fields) {
		add(ident(f.Name), newInput(f))
	}
	for _, r := range e.References {
		add(snake(r.Name)+"_id", input{Name: exported(r.Name + "-id"), JSON: lower(r.Name + "-id"),
			Kind: "number", Optional: r.Optional})
	}
	d.Query = fmt.Sprintf("SELECT %s FROM %s WHERE id = $1", strings.Join(columns, ", "), ident(e.Plural))
	for i, c := range s.Checks {
		group, optional := "id", ""
		if c.From != nil {
			d.Early = true
			group = "record." + exported(c.From.Name+"-id")
			if c.From.Optional {
				optional, group = group, "*"+group
			}
		}
		asked, options := callerQuestions(m, c, i+1, group, "caller")
		d.Questions = append(d.Questions, asked...)
		var pieces []string
		for _, part := range c.Message {
			pieces = append(pieces, strconv.Quote(part.Text))
		}
		d.Steps = append(d.Steps, step{Options: options, Message: strings.Join(pieces, " + "), Unlinked: optional})
	}
	if d.Early {
		d.Hidden = d.Steps[0].Message
	}
	return d
}

var singleSource = replaceTildes(`
{{define "one-dac"}}package dac

import (
	"context"

	"{{.Module}}/internal/domain"
)

// {{.Method}}Store is the data the request needs.
type {{.Method}}Store interface {
	Find(ctx context.Context, id int64) (domain.{{.Name}}, bool, error)
{{- range .Questions}}
	{{.Name}}(ctx context.Context, {{.Params}}) (bool, error)
{{- end}}
}
{{end}}

{{define "one-dal"}}package dal

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"{{.Module}}/internal/domain"
)

// {{.Method}}Store runs the queries in PostgreSQL.
type {{.Method}}Store struct {
	db *pgxpool.Pool
}

// New{{.Method}}Store returns a store on this pool.
func New{{.Method}}Store(db *pgxpool.Pool) *{{.Method}}Store {
	return &{{.Method}}Store{db: db}
}

// Find reads the record with this ID.
func (s *{{.Method}}Store) Find(ctx context.Context, id int64) (domain.{{.Name}}, bool, error) {
	var record domain.{{.Name}}
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, id).Scan(&record.ID,
{{- range .Scan}}
		{{.}},
{{- end}}
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return record, false, nil
	}
	return record, err == nil, err
}
{{range .Questions}}
// {{.Name}} answers one check.
func (s *{{$.Method}}Store) {{.Name}}(ctx context.Context, {{.Params}}) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, {{.Args}}).Scan(&found)
	return found, err
}
{{end}}{{end}}

{{define "one-service"}}package service

import (
	"context"

	"{{.Module}}/internal/dac"
	"{{.Module}}/internal/domain"
)

// {{.Method}}Service runs the request.
type {{.Method}}Service struct {
	store dac.{{.Method}}Store
}

// New{{.Method}}Service returns the service.
func New{{.Method}}Service(store dac.{{.Method}}Store) *{{.Method}}Service {
	return &{{.Method}}Service{store: store}
}

// {{.Method}} returns one {{.Word}}, if the checks pass.
func (s *{{.Method}}Service) {{.Method}}(ctx context.Context, id, caller int64) (domain.{{.Name}}, error) {
	var none domain.{{.Name}}
{{- if .Early}}
	record, found, err := s.store.Find(ctx, id)
	if err != nil {
		return none, err
	}
	// Answering "not found" would show which numbers exist.
	if !found {
		return none, domain.Forbidden({{.Hidden}})
	}
{{- end}}
{{- range .Steps}}
{{- if .Unlinked}}
	if {{.Unlinked}} == nil {
		return none, domain.Forbidden({{.Message}})
	}
{{- end}}
	{
		held, err := {{(index .Options 0).Call}}
		if err != nil {
			return none, err
		}
		allowed := {{if (index .Options 0).Not}}!{{end}}held
{{- range slice .Options 1}}
		if !allowed {
			held, err = {{.Call}}
			if err != nil {
				return none, err
			}
			allowed = {{if .Not}}!{{end}}held
		}
{{- end}}
		if !allowed {
			return none, domain.Forbidden({{.Message}})
		}
	}
{{- end}}
{{- if not .Early}}
	record, found, err := s.store.Find(ctx, id)
	if err != nil {
		return none, err
	}
	if !found {
		return none, domain.NotFound("there is no such {{.Word}}")
	}
{{- end}}
	return record, nil
}
{{end}}

{{define "one-handler"}}package handler

import (
	"net/http"
	"strconv"
{{- if .Dates}}
	"time"
{{- end}}

	"{{.Module}}/internal/service"
)

{{template "response-type" .}}
// {{.Method}} handles GET {{.Path}}.
{{- if .Label}}
// ({{.Label}})
{{- end}}
func {{.Method}}(s *service.{{.Method}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			reply(w, http.StatusNotFound, map[string][]string{"errors": {"there is no such {{.Word}}"}})
			return
		}
		record, err := s.{{.Method}}(r.Context(), id, signedIn(r))
		if err != nil {
			fail(w, err)
			return
		}
{{template "response-value" .}}
		reply(w, http.StatusOK, response)
	}
}
{{end}}
`)
