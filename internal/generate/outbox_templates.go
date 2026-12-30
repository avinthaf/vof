package generate

// The Go code for the outbox and its worker.
var outboxSource = replaceTildes(`
{{define "event"}}package domain

// {{.Method}}Event holds what {{.Key}} reads, as it was when saved.
type {{.Method}}Event struct {
{{- range .Event}}
	{{.Name}} {{.Type}} ~json:"{{.JSON}}"~
{{- end}}
}
{{end}}

{{define "reaction"}}package service

import (
	"context"
	"encoding/json"
{{- if .Clock}}
	"time"
{{- end}}

	"{{.Module}}/internal/dac"
	"{{.Module}}/internal/domain"
)

// {{.Method}} runs the {{.Key}} scenario for the worker.
type {{.Method}} struct {
	store dac.{{.Method}}Store
{{- range .Deps}}
	{{.Var}} dac.{{.Target}}Store
{{- end}}
}

// New{{.Method}} returns a handler that uses the given stores.
func New{{.Method}}(store dac.{{.Method}}Store{{range .Deps}}, {{.Var}} dac.{{.Target}}Store{{end}}) *{{.Method}} {
	return &{{.Method}}{store: store{{range .Deps}}, {{.Var}}: {{.Var}}{{end}}}
}

// Handle creates the record, unless a check says to do nothing.
func (s *{{.Method}}) Handle(ctx context.Context, payload []byte) error {
	var event domain.{{.Method}}Event
	if err := json.Unmarshal(payload, &event); err != nil {
		return err
	}
{{- range .Skips}}
	if {{.}} {
		return nil
	}
{{- end}}
	var record domain.{{.Target}}
{{- range .Sets}}
	{{.Code}}
{{- end}}
	return s.store.{{.Method}}Insert(ctx, &record)
}
{{end}}

{{define "service-events"}}package service

import "strconv"

// asText writes a saved value as text. An empty one is "".
func asText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case *string:
		if v != nil {
			return *v
		}
	case int64:
		return strconv.FormatInt(v, 10)
	case *int64:
		if v != nil {
			return strconv.FormatInt(*v, 10)
		}
	}
	return ""
}

// sameID reports whether two links point to the same record.
func sameID(a, b *int64) bool { return a != nil && b != nil && *a == *b }
{{end}}

{{define "dac-outbox"}}package dac

import (
	"context"
	"time"
)

// Event is one piece of work waiting in the outbox.
type Event struct {
	ID       int64
	Handler  string
	Payload  []byte
	Attempts int
}

// OutboxStore keeps work to be done after a request.
type OutboxStore interface {
	Add(ctx context.Context, handler string, payload []byte) error
	// Next locks the oldest ready event, so no other worker takes it.
	Next(ctx context.Context) (Event, bool, error)
	Done(ctx context.Context, id int64) error
	Retry(ctx context.Context, id int64, wait time.Duration, failed bool, reason string) error
	Clean(ctx context.Context, age time.Duration) error
}
{{end}}

{{define "dal-outbox"}}package dal

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"{{.Module}}/internal/dac"
)

// OutboxStore reads and writes the vof_outbox table.
type OutboxStore struct {
	db *pgxpool.Pool
}

// NewOutboxStore returns a store that uses the given pool.
func NewOutboxStore(db *pgxpool.Pool) *OutboxStore {
	return &OutboxStore{db: db}
}

// Add saves an event. It joins the request's transaction.
func (s *OutboxStore) Add(ctx context.Context, handler string, payload []byte) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~INSERT INTO vof_outbox (handler, payload) VALUES ($1, $2)~, handler, payload)
	return err
}

// Next locks the oldest ready event and skips ones already taken.
func (s *OutboxStore) Next(ctx context.Context) (dac.Event, bool, error) {
	var e dac.Event
	err := conn(ctx, s.db).QueryRow(ctx,
		~SELECT id, handler, payload, attempts FROM vof_outbox
		 WHERE done_at IS NULL AND failed_at IS NULL AND next_try_at <= now()
		 ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED~,
	).Scan(&e.ID, &e.Handler, &e.Payload, &e.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, false, nil
	}
	return e, err == nil, err
}

// Done marks an event as handled.
func (s *OutboxStore) Done(ctx context.Context, id int64) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~UPDATE vof_outbox SET done_at = now() WHERE id = $1~, id)
	return err
}

// Retry records a failure and when to try again.
func (s *OutboxStore) Retry(ctx context.Context, id int64, wait time.Duration, failed bool, reason string) error {
	_, err := conn(ctx, s.db).Exec(ctx,
		~UPDATE vof_outbox SET attempts = attempts + 1, last_error = $2,
		 next_try_at = now() + $3, failed_at = CASE WHEN $4 THEN now() END
		 WHERE id = $1~, id, reason, wait, failed)
	return err
}

// Clean removes handled events older than age. Failed ones are kept.
func (s *OutboxStore) Clean(ctx context.Context, age time.Duration) error {
	_, err := conn(ctx, s.db).Exec(ctx, ~DELETE FROM vof_outbox WHERE done_at < now() - $1::interval~, age)
	return err
}
{{end}}

{{define "worker"}}// Package worker runs the "when" scenarios from the outbox.
package worker

import (
	"context"
	"fmt"
	"log"
	"time"

	"{{.Module}}/internal/dac"
)

// Handler does the work for one saved event.
type Handler func(ctx context.Context, payload []byte) error

const (
	pause = time.Second
	tries = 10
	keep  = 7 * 24 * time.Hour
)

// Run handles events until ctx ends.
func Run(ctx context.Context, outbox dac.OutboxStore, tx dac.Transactor, handlers map[string]Handler) {
	var cleaned time.Time
	for {
		for next(ctx, outbox, tx, handlers) {
		}
		if time.Since(cleaned) > time.Hour {
			if err := outbox.Clean(ctx, keep); err != nil {
				log.Print("outbox: ", err)
			}
			cleaned = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// Drain handles every event that is ready now.
func Drain(ctx context.Context, outbox dac.OutboxStore, tx dac.Transactor, handlers map[string]Handler) {
	for next(ctx, outbox, tx, handlers) {
	}
}

// next handles one event. It reports whether there may be more.
func next(ctx context.Context, outbox dac.OutboxStore, tx dac.Transactor, handlers map[string]Handler) bool {
	var event dac.Event
	found := false
	// The work and the "done" mark succeed or fail together.
	err := tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		event, found, err = outbox.Next(ctx)
		if err != nil || !found {
			return err
		}
		if err := handle(ctx, handlers, event); err != nil {
			return err
		}
		return outbox.Done(ctx, event.ID)
	})
	if err == nil {
		return found
	}
	log.Print("outbox: ", event.Handler, ": ", err)
	if !found {
		return false
	}
	// Wait 2s, 4s, 8s and so on before trying again.
	wait := time.Second << min(event.Attempts+1, tries)
	if err := outbox.Retry(ctx, event.ID, wait, event.Attempts+1 >= tries, err.Error()); err != nil {
		log.Print("outbox: ", err)
		return false
	}
	return true
}

// handle turns a panic into an error, so one bad event cannot stop the app.
func handle(ctx context.Context, handlers map[string]Handler, event dac.Event) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	run, ok := handlers[event.Handler]
	if !ok {
		return fmt.Errorf("no scenario is called %q", event.Handler)
	}
	return run(ctx, event.Payload)
}
{{end}}
`)
