package generate

// The Go code that keeps a history of changes.
var logSource = replaceTildes(`
{{define "log-entry"}}package domain

// LogEntry is one line of a record's history.
// It keeps names as well as IDs, so it reads well after deletes.
type LogEntry struct {
	RecordID   int64
	RecordName string
	ActorID    int64
	ActorName  string
	Action     string  // "created", "changed" or "deleted"
	Field      *string // nil for a delete
	From, To   *string
	FromName   *string // set when the field is a link
	ToName     *string
}
{{end}}

{{define "log-values"}}package service

import (
	"fmt"
	"strconv"
	"time"
)

// logText writes a value as the history stores it. Nil means empty.
func logText(value any) *string {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case *string:
		return v
	case int64:
		text = strconv.FormatInt(v, 10)
	case *int64:
		if v == nil {
			return nil
		}
		return logText(*v)
	case bool:
		text = strconv.FormatBool(v)
	case *bool:
		if v == nil {
			return nil
		}
		return logText(*v)
	case time.Time:
		text = v.UTC().Format(time.RFC3339)
	case *time.Time:
		if v == nil {
			return nil
		}
		return logText(*v)
	case time.Duration:
		minutes := int(v / time.Minute)
		text = fmt.Sprintf("%02d:%02d:%02d", minutes/(24*60), minutes/60%24, minutes%60)
	case *time.Duration:
		if v == nil {
			return nil
		}
		return logText(*v)
	}
	return &text
}

// logDate drops the time of day.
func logDate(value any) *string {
	switch v := value.(type) {
	case time.Time:
		text := v.Format(time.DateOnly)
		return &text
	case *time.Time:
		if v != nil {
			return logDate(*v)
		}
	}
	return nil
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
{{end}}

{{define "service-log"}}package service

import (
	"context"

	"{{.Module}}/internal/domain"
)
{{with .Log}}
// logEntry starts a history line with who did it, and to what.
func (s *{{$.Name}}Service) logEntry(ctx context.Context, id, actorID int64, action string) (domain.LogEntry, error) {
	entry := domain.LogEntry{RecordID: id, ActorID: actorID, Action: action}
	var err error
{{- if .Own}}
	if entry.RecordName, err = s.store.{{.Own}}(ctx, id); err != nil {
		return entry, err
	}
{{- end}}
{{- if .ActorName}}
	entry.ActorName, err = s.{{.Actor}}.{{.ActorName}}(ctx, actorID)
{{- end}}
	return entry, err
}
{{if $.LogsCreate}}
// logCreation adds one line for each logged value the new record holds.
func (s *{{$.Name}}Service) logCreation(ctx context.Context, after domain.{{$.Name}}, actorID int64) error {
{{- range .Changes}}
	if to := {{.After}}; to != nil && *to != "" {
		entry, err := s.logEntry(ctx, after.ID, actorID, "created")
		if err != nil {
			return err
		}
		field := "{{.Name}}"
		entry.Field, entry.To = &field, to
{{- if .Lookup}}
		name, err := s.{{.Lookup}}(ctx, {{if .Optional}}*{{end}}{{.ID}})
		if err != nil {
			return err
		}
		entry.ToName = &name
{{- end}}
		if err := s.store.Log(ctx, entry); err != nil {
			return err
		}
	}
{{- end}}
	return nil
}
{{end}}
{{- if $.LogsUpdate}}
// logChanges adds one line for each logged value that changed.
func (s *{{$.Name}}Service) logChanges(ctx context.Context, before, after domain.{{$.Name}}, actorID int64) error {
{{- range .Changes}}
	if from, to := {{.Before}}, {{.After}}; !{{.Same}}(from, to) {
		entry, err := s.logEntry(ctx, after.ID, actorID, "changed")
		if err != nil {
			return err
		}
		field := "{{.Name}}"
		entry.Field, entry.From, entry.To = &field, from, to
{{- if .Lookup}}
{{- if .Optional}}
		if {{.OldID}} != nil {
			name, err := s.{{.Lookup}}(ctx, *{{.OldID}})
			if err != nil {
				return err
			}
			entry.FromName = &name
		}
		if {{.ID}} != nil {
			name, err := s.{{.Lookup}}(ctx, *{{.ID}})
			if err != nil {
				return err
			}
			entry.ToName = &name
		}
{{- else}}
		oldName, err := s.{{.Lookup}}(ctx, {{.OldID}})
		if err != nil {
			return err
		}
		newName, err := s.{{.Lookup}}(ctx, {{.ID}})
		if err != nil {
			return err
		}
		entry.FromName, entry.ToName = &oldName, &newName
{{- end}}
{{- end}}
		if err := s.store.Log(ctx, entry); err != nil {
			return err
		}
	}
{{- end}}
	return nil
}
{{end}}
{{- if $.LogsDelete}}
// logDeletion records who removed a record. Call it before deleting.
func (s *{{$.Name}}Service) logDeletion(ctx context.Context, id, actorID int64) error {
	entry, err := s.logEntry(ctx, id, actorID, "deleted")
	if err != nil {
		return err
	}
	return s.store.Log(ctx, entry)
}
{{end}}{{end}}{{end}}

{{define "dal-log"}}package dal

import (
	"context"

	"{{.Module}}/internal/domain"
)

// Log adds one line to the history.
func (s *{{.Name}}Store) Log(ctx context.Context, e domain.LogEntry) error {
	_, err := conn(ctx, s.db).Exec(ctx,
		~{{.Log.Insert}}~,
		e.RecordID, e.ActorID, e.ActorName, e.RecordName, e.Action, e.Field, e.From, e.FromName, e.To, e.ToName)
	return err
}
{{end}}
`)
