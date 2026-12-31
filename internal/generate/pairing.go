package generate

import (
	"fmt"
	"strconv"
	"strings"

	"vof/internal/model"
)

// pairingData is what the four layers of a link request need.
type pairingData struct {
	Module, Method, File, Path string
	GroupWord, MemberWord      string
	MemberKey                  string // JSON name of the member's ID
	Field                      string // field name, for a sent value
	FieldKey, FieldName        string // its JSON key and Go name, when sent
	Allowed                    []string
	Most                       int
	Lock, Exists, Save         string
	SaveArgs                   string
	Questions                  []question
	Steps                      []step
	Used                       bool // some step comes after the existence test
}

// question is one query of the store.
type question struct {
	Name, Query, Params, Args string
}

// step is one check of the service, or the test that the records exist.
type step struct {
	Exists  bool
	Options []ask // passing any one is enough
	Kind    string
	Message string
	// Unlinked is an optional link that must be set first.
	Unlinked string
}

type ask struct {
	Call string
	Not  bool
}

func pairData(m *model.Model, module string, p *model.Pairing) *pairingData {
	table, a, b := pairTable(m, p.Pair)
	group, member := snake(p.Group.Name)+"_id", snake(p.Member.Name)+"_id"
	_, _ = a, b
	d := &pairingData{
		Module: module, Method: exported(p.Name), File: snake(p.Name),
		Path:      "/" + p.Group.Plural + "/{id}/" + p.Member.Plural,
		GroupWord: words(p.Group.Name), MemberWord: words(p.Member.Name),
		MemberKey: lower(p.Member.Name + "-id"),
		Lock:      fmt.Sprintf("SELECT id FROM %s WHERE id = $1 FOR UPDATE", ident(p.Group.Plural)),
		Exists:    fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1)", ident(p.Member.Plural)),
	}
	columns, values, args := group+", "+member, "$1, $2", "group, member"
	update := "NOTHING"
	if f := p.Field; f != nil {
		column := ident(f.Name)
		columns, values = columns+", "+column, values+", $3"
		update = fmt.Sprintf("UPDATE SET %s = EXCLUDED.%s", column, column)
		args += ", value"
		if p.Param {
			d.Field, d.FieldKey, d.FieldName = f.Name, lower("new-"+f.Name), exported("new-"+f.Name)
			d.Allowed = f.Values
			if f.AtMost != nil {
				d.Most = *f.AtMost
			}
			d.SaveArgs = "in." + d.FieldName
		} else {
			d.SaveArgs = strconv.Quote(p.Value)
		}
	}
	d.Save = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s, %s) DO %s",
		table, columns, values, group, member, update)

	exists := false
	for i, c := range p.Checks {
		s := step{Kind: "domain.Conflict"}
		name := func(what string) string { return fmt.Sprintf("%s%d", what, i+1) }
		if c.Caller == nil && !exists {
			d.Steps, exists = append(d.Steps, step{Exists: true}), true
		}
		switch {
		case c.Caller != nil:
			s.Kind = "domain.Forbidden"
			var asked []question
			asked, s.Options = callerQuestions(m, c.Caller, i+1, "in.ID", "in.Caller")
			d.Questions = append(d.Questions, asked...)
		case c.Mine != nil:
			q := question{Name: name("Matches"), Params: "group, member int64", Args: "group, member",
				Query: fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s m JOIN %s g ON g.%s_id = m.%s_id WHERE g.id = $1 AND m.id = $2)",
					ident(p.Member.Plural), ident(p.Group.Plural), snake(c.Theirs.Name), snake(c.Mine.Name))}
			d.Questions = append(d.Questions, q)
			s.Options = []ask{{fmt.Sprintf("s.store.%s(ctx, in.ID, in.Member)", q.Name), false}}
		default:
			column := ident(p.Field.Name)
			q := question{Name: name("Holds"), Params: "group, member int64, value string", Args: "group, member, value",
				Query: fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s = $1 AND %s = $2 AND ($3 = '' OR %s::text = $3))",
					table, group, member, column)}
			d.Questions = append(d.Questions, q)
			value := strconv.Quote(c.Value)
			if c.Param {
				value = "in." + d.FieldName
			}
			s.Options = []ask{{fmt.Sprintf("s.store.%s(ctx, in.ID, in.Member, %s)", q.Name, value), true}}
		}
		var pieces []string
		for _, part := range c.Message {
			if part.Param != "" {
				pieces = append(pieces, "in."+d.FieldName)
				continue
			}
			pieces = append(pieces, strconv.Quote(part.Text))
		}
		s.Message = strings.Join(pieces, " + ")
		d.Steps = append(d.Steps, s)
	}
	if !exists {
		d.Steps = append(d.Steps, step{Exists: true})
	}
	return d
}

// callerQuestions are the queries behind one membership check.
func callerQuestions(m *model.Model, c *model.Check, n int, id, caller string) (questions []question, asks []ask) {
	for j, one := range c.Any() {
		pairs, _, _ := pairTable(m, one.Pair)
		column := ident(one.Field)
		q := question{Name: fmt.Sprintf("Caller%d_%d", n, j+1), Params: "group, caller int64, value string",
			Args: "group, caller, value"}
		where := fmt.Sprintf("%s_id = $1 AND %s_id = $2 AND %s IS NOT NULL AND ($3 = '' OR %s::text = $3)",
			snake(one.Group), snake(one.Other()), column, column)
		call := fmt.Sprintf("s.store.%s(ctx, %s, %s, %q)", q.Name, id, caller, one.Value)
		if one.Nobody {
			q.Params, q.Args = "group int64, value string", "group, value"
			where = fmt.Sprintf("%s_id = $1 AND %s IS NOT NULL AND ($2 = '' OR %s::text = $2)", snake(one.Group), column, column)
			call = fmt.Sprintf("s.store.%s(ctx, %s, %q)", q.Name, id, one.Value)
		}
		q.Query = fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s)", pairs, where)
		questions = append(questions, q)
		asks = append(asks, ask{call, one.Nobody})
	}
	return questions, asks
}

var pairSource = replaceTildes(`
{{define "pair-dac"}}package dac

import "context"

// {{.Method}}Store is the data the request needs.
type {{.Method}}Store interface {
	Lock(ctx context.Context, group int64) (bool, error)
	Exists(ctx context.Context, member int64) (bool, error)
{{- range .Questions}}
	{{.Name}}(ctx context.Context, {{.Params}}) (bool, error)
{{- end}}
	Save(ctx context.Context, group, member int64{{if .SaveArgs}}, value string{{end}}) error
}
{{end}}

{{define "pair-dal"}}package dal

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

// Lock holds the {{.GroupWord}}, so two requests cannot both pass the checks.
func (s *{{.Method}}Store) Lock(ctx context.Context, group int64) (bool, error) {
	var id int64
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Lock}}~, group).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Exists reports whether there is such a {{.MemberWord}}.
func (s *{{.Method}}Store) Exists(ctx context.Context, member int64) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Exists}}~, member).Scan(&found)
	return found, err
}
{{range .Questions}}
// {{.Name}} answers one check.
func (s *{{$.Method}}Store) {{.Name}}(ctx context.Context, {{.Params}}) (bool, error) {
	var found bool
	err := conn(ctx, s.db).QueryRow(ctx, ~{{.Query}}~, {{.Args}}).Scan(&found)
	return found, err
}
{{end}}
// Save adds the pair, or changes the one there.
func (s *{{.Method}}Store) Save(ctx context.Context, group, member int64{{if .SaveArgs}}, value string{{end}}) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~{{.Save}}~, group, member{{if .SaveArgs}}, value{{end}})
	return err
}
{{end}}

{{define "pair-service"}}package service

import (
	"context"

	"{{.Module}}/internal/dac"
	"{{.Module}}/internal/domain"
)

// {{.Method}}Input is what the request says.
type {{.Method}}Input struct {
	ID, Member, Caller int64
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
		there, err := s.store.Lock(ctx, in.ID)
		if err != nil {
			return err
		}
{{- range .Steps}}
{{- if .Exists}}
		if !there {
			return domain.NotFound("there is no such {{$.GroupWord}}")
		}
		if found, err := s.store.Exists(ctx, in.Member); err != nil {
			return err
		} else if !found {
			return domain.Missing("the {{$.MemberWord}} does not exist")
		}
{{- else}}
		{
			held, err := {{(index .Options 0).Call}}
			if err != nil {
				return err
			}
			allowed := {{if (index .Options 0).Not}}!{{end}}held
{{- range slice .Options 1}}
			if !allowed {
				held, err = {{.Call}}
				if err != nil {
					return err
				}
				allowed = {{if .Not}}!{{end}}held
			}
{{- end}}
			if !allowed {
				return {{.Kind}}({{.Message}})
			}
		}
{{- end}}
{{- end}}
		return s.store.Save(ctx, in.ID, in.Member{{if .SaveArgs}}, {{.SaveArgs}}{{end}})
	})
}
{{end}}

{{define "pair-handler"}}package handler

import (
	"net/http"
	"strconv"

	"{{.Module}}/internal/service"
)

// {{.Method}}Request is the JSON the caller sends.
type {{.Method}}Request struct {
	Member *int64 ~json:"{{.MemberKey}}"~
{{- if .FieldName}}
	{{.FieldName}} *string ~json:"{{.FieldKey}}"~
{{- end}}
}

// {{.Method}} handles POST {{.Path}}.
func {{.Method}}(s *service.{{.Method}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			reply(w, http.StatusNotFound, map[string][]string{"errors": {"there is no such {{.GroupWord}}"}})
			return
		}
		var request {{.Method}}Request
		if !read(w, r, &request) {
			return
		}
		var problems []string
		if request.Member == nil {
			problems = append(problems, "{{.MemberKey}} is required")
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
		in := service.{{.Method}}Input{ID: id, Member: *request.Member, Caller: signedIn(r)}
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
