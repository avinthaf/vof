package generate

import (
	"fmt"
	"strconv"
	"strings"

	"vof/internal/model"
)

// rosterData is what the layers of a list of members need.
type rosterData struct {
	Module, Method, File, Path, Label string
	Name, Role                        string // User, Role
	Query                             string
	Scan                              []string
	Outputs                           []input
	Dates                             bool
	DomainTime                        bool
	Default, Max                      int
	Questions                         []question
	Steps                             []step
}

func rosterOf(m *model.Model, module string, r *model.Roster) *rosterData {
	e := r.Member
	d := &rosterData{Module: module, Method: exported(r.Name), File: snake(r.Name), Label: r.Label,
		Path: "/" + r.Group.Plural + "/{id}/" + e.Plural, Name: exported(e.Name), Role: exported(r.Field.Name),
		Default: r.Default, Max: r.Max}
	columns := []string{"m.id"}
	add := func(column string, stored input) {
		columns = append(columns, column)
		d.Scan = append(d.Scan, "&record."+stored.Name)
		d.Outputs = append(d.Outputs, stored)
		d.Dates = d.Dates || stored.Kind == "date" || stored.Kind == "datetime"
	}
	for _, f := range shown(e.Fields) {
		add("m."+ident(f.Name), newInput(f))
	}
	for _, link := range e.References {
		add("m."+snake(link.Name)+"_id", input{Name: exported(link.Name + "-id"), JSON: lower(link.Name + "-id"),
			Kind: "number", Optional: link.Optional})
	}
	value := newInput(r.Field)
	value.Optional = false
	add("p."+ident(r.Field.Name), value)

	table, _, _ := pairTable(m, r.Pair)
	d.Query = fmt.Sprintf("SELECT %s FROM %s p JOIN %s m ON m.id = p.%s_id WHERE p.%s_id = $1 AND p.%s IS NOT NULL AND ($3::bigint IS NULL OR m.id < $3) ORDER BY m.id DESC LIMIT $2",
		strings.Join(columns, ", "), table, ident(e.Plural), snake(e.Name), snake(r.Group.Name), ident(r.Field.Name))
	for i, c := range r.Checks {
		asked, options := callerQuestions(m, c, i+1, "id", "caller")
		d.Questions = append(d.Questions, asked...)
		var pieces []string
		for _, part := range c.Message {
			pieces = append(pieces, strconv.Quote(part.Text))
		}
		d.Steps = append(d.Steps, step{Options: options, Message: strings.Join(pieces, " + ")})
	}
	return d
}

var rosterSource = replaceTildes(`
{{define "members-domain"}}package domain

// {{.Method}}Item is one member, with what the pair holds.
type {{.Method}}Item struct {
	{{.Name}}
	{{.Role}} string
}
{{end}}

{{define "members-dac"}}package dac

import (
	"context"

	"{{.Module}}/internal/domain"
)

// {{.Method}}Store is the data the request needs.
type {{.Method}}Store interface {
	{{.Method}}(ctx context.Context, group int64, after *domain.Position, limit int) ([]domain.{{.Method}}Item, *domain.Position, error)
{{- range .Questions}}
	{{.Name}}(ctx context.Context, {{.Params}}) (bool, error)
{{- end}}
}
{{end}}

{{define "members-dal"}}package dal

import (
	"context"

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

// {{.Method}} returns one page of members, newest first, and where the next starts.
func (s *{{.Method}}Store) {{.Method}}(ctx context.Context, group int64, after *domain.Position, limit int) ([]domain.{{.Method}}Item, *domain.Position, error) {
	var last *int64
	if after != nil {
		last = &after.ID
	}
	// One extra row shows whether there is another page.
	rows, err := conn(ctx, s.db).Query(ctx, ~{{.Query}}~, group, limit+1, last)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var records []domain.{{.Method}}Item
	for rows.Next() {
		var record domain.{{.Method}}Item
		if err := rows.Scan(&record.ID,
{{- range .Scan}}
			{{.}},
{{- end}}
		); err != nil {
			return nil, nil, err
		}
		if len(records) == limit {
			end := records[limit-1].ID
			return records, &domain.Position{ID: end}, nil
		}
		records = append(records, record)
	}
	return records, nil, rows.Err()
}
{{range .Questions}}
// {{.Name}} answers one check.
func (s *{{$.Method}}Store) {{.Name}}(ctx context.Context, {{.Params}}) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, {{.Args}}).Scan(&found)
	return found, err
}
{{end}}{{end}}

{{define "members-service"}}package service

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

// {{.Method}} returns the members, if the checks pass.
func (s *{{.Method}}Service) {{.Method}}(ctx context.Context, id, caller int64, after *domain.Position, limit int) ([]domain.{{.Method}}Item, *domain.Position, error) {
{{- range .Steps}}
	{
		held, err := {{(index .Options 0).Call}}
		if err != nil {
			return nil, nil, err
		}
		allowed := {{if (index .Options 0).Not}}!{{end}}held
{{- range slice .Options 1}}
		if !allowed {
			held, err = {{.Call}}
			if err != nil {
				return nil, nil, err
			}
			allowed = {{if .Not}}!{{end}}held
		}
{{- end}}
		if !allowed {
			return nil, nil, domain.Forbidden({{.Message}})
		}
	}
{{- end}}
	return s.store.{{.Method}}(ctx, id, after, limit)
}
{{end}}

{{define "members-handler"}}package handler

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
{{- if .Dates}}
	"time"
{{- end}}

	"{{.Module}}/internal/domain"
	"{{.Module}}/internal/service"
)

{{template "response-type" .}}
// {{.Method}} handles GET {{.Path}}.
{{- if .Label}}
// ({{.Label}})
{{- end}}
func {{.Method}}(s *service.{{.Method}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// A group that isn't there has ID 0, so the checks refuse it.
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		limit := {{.Default}}
		if sent := r.URL.Query().Get("pageSize"); sent != "" {
			n, err := strconv.Atoi(sent)
			if err != nil || n < 1 || n > {{.Max}} {
				fail(w, domain.Invalid(fmt.Sprintf("pageSize must be between 1 and %d", {{.Max}})))
				return
			}
			limit = n
		}
		var after *domain.Position
		if sent := r.URL.Query().Get("cursor"); sent != "" {
			data, err := base64.RawURLEncoding.DecodeString(sent)
			if err != nil || json.Unmarshal(data, &after) != nil {
				fail(w, domain.Invalid("that cursor is not valid"))
				return
			}
		}
		records, next, err := s.{{.Method}}(r.Context(), id, signedIn(r), after, limit)
		if err != nil {
			fail(w, err)
			return
		}
		items := []{{.Method}}Response{}
		for _, record := range records {
{{template "response-value" .}}
			items = append(items, response)
		}
		var cursor *string // null when this is the last page
		if next != nil {
			data, err := json.Marshal(next)
			if err != nil {
				fail(w, err)
				return
			}
			text := base64.RawURLEncoding.EncodeToString(data)
			cursor = &text
		}
		reply(w, http.StatusOK, map[string]any{"items": items, "nextCursor": cursor})
	}
}
{{end}}
`)
