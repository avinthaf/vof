package generate

// The Go code that lists records, one page at a time.
var listSource = replaceTildes(`
{{define "page"}}package domain

// Position marks the last record of a page.
type Position struct {
	Value string // what the list is ordered by
	ID    int64
}

// Invalid means the request cannot be understood.
type Invalid string

func (i Invalid) Error() string { return string(i) }
{{end}}

{{define "dal-list"}}package dal

import (
	"context"
{{- if .List.Cursor}}
	"errors"
	"strings"
{{- end}}

{{- if .List.Cursor}}

	"github.com/jackc/pgx/v5/pgconn"
{{- end}}

	"{{.Module}}/internal/domain"
)
{{with .List}}
// {{.Method}} returns one page, and where the next one starts.
func (s *{{$.Name}}Store) {{.Method}}(ctx context.Context, owner int64, after *domain.Position, limit int{{if .Filtered}}, viewer int64{{end}}) ([]domain.{{$.Name}}, *domain.Position, error) {
	// One extra row shows whether there is another page.
	query, args := ~{{.First}}~, []any{owner, limit + 1{{if .Filtered}}, viewer{{end}}}
	if after != nil {
		query, args = ~{{.After}}~, append(args, after.Value, after.ID)
	}
	rows, err := conn(ctx, s.db).Query(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var records []domain.{{$.Name}}
	var next *domain.Position
	var last domain.Position
	for rows.Next() {
		var record domain.{{$.Name}}
		var value string
		if err := rows.Scan(&record.ID,
{{- range .Scan}}
			{{.}},
{{- end}}
			&value,
		); err != nil {
			return nil, nil, err
		}
		if len(records) == limit {
			next = &last
			break
		}
		records = append(records, record)
		last = domain.Position{Value: value, ID: record.ID}
	}
	rows.Close()
	err = rows.Err()
{{- if .Cursor}}

	// Class 22 is bad data: the cursor was altered.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		err = domain.Invalid("that cursor is not valid")
	}
{{- end}}
	return records, next, err
}
{{end}}{{end}}

{{define "service-list"}}package service

import (
	"context"

	"{{.Module}}/internal/domain"
)
{{with .List}}
// {{.Method}} lists {{if .Named}}the records under the one the caller names{{else}}the caller's records{{end}}.
func (s *{{$.Name}}Service) {{.Method}}(ctx context.Context, after *domain.Position, limit int{{if .Named}}, owner{{end}}, {{.Current}} int64) ([]domain.{{$.Name}}, *domain.Position, error) {
{{- range .Checks}}
	{
		held, err := {{(index .Allow 0).Call}}
		if err != nil {
			return nil, nil, err
		}
		allowed := {{if (index .Allow 0).Not}}!{{end}}held
{{- range slice .Allow 1}}
		if !allowed {
			held, err = {{.Call}}
			if err != nil {
				return nil, nil, err
			}
			allowed = {{if .Not}}!{{end}}held
		}
{{- end}}
		if !allowed {
{{- range .Lookups}}
		{{.Var}}, err := s.{{.Dep}}.{{.Method}}(ctx, {{$.List.Current}})
		if err != nil {
			return nil, nil, err
		}
{{- end}}
			return nil, nil, domain.Forbidden({{.Message}})
		}
	}
{{- end}}
{{- if .Named}}
	return s.store.{{.Method}}(ctx, owner, after, limit{{if .Filtered}}, {{.Current}}{{end}})
{{- else if .Through}}
	mine, err := s.{{.Dep}}.{{.Through}}(ctx, {{.Current}})
	if err != nil || mine == nil {
		return nil, nil, err
	}
	return s.store.{{.Method}}(ctx, *mine, after, limit{{if .Filtered}}, {{.Current}}{{end}})
{{- else}}
	return s.store.{{.Method}}(ctx, {{.Current}}, after, limit{{if .Filtered}}, {{.Current}}{{end}})
{{- end}}
}
{{end}}{{end}}

{{define "handler-list"}}package handler

import (
{{- if .List.Cursor}}
	"encoding/base64"
	"encoding/json"
{{- end}}
	"fmt"
	"net/http"
	"strconv"
{{- if .List.Dates}}
	"time"
{{- end}}

	"{{.Module}}/internal/domain"
	"{{.Module}}/internal/service"
)
{{with .List}}
{{template "response-type" .}}
// {{.Method}} handles GET {{.Path}}.
{{- if .Label}}
// ({{.Label}})
{{- end}}
func {{.Method}}(s *service.{{$.Name}}Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
{{- if .Cursor}}
		if sent := r.URL.Query().Get("cursor"); sent != "" {
			data, err := base64.RawURLEncoding.DecodeString(sent)
			if err != nil || json.Unmarshal(data, &after) != nil {
				fail(w, domain.Invalid("that cursor is not valid"))
				return
			}
		}
{{- end}}
{{- if .Named}}
		owner, err := strconv.ParseInt(r.URL.Query().Get("{{.Named}}"), 10, 64)
		if err != nil {
			fail(w, domain.Invalid("{{.Named}} is required"))
			return
		}
{{- end}}
		records, {{if .Cursor}}next{{else}}_{{end}}, err := s.{{.Method}}(r.Context(), after, limit{{if .Named}}, owner{{end}}, signedIn(r))
		if err != nil {
			fail(w, err)
			return
		}
		items := []{{.Method}}Response{}
		for _, record := range records {
{{template "response-value" .}}
			items = append(items, response)
		}
{{- if .Cursor}}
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
{{- else}}
		reply(w, http.StatusOK, map[string]any{"items": items})
{{- end}}
	}
}
{{end}}{{end}}
`)
