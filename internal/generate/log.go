package generate

import (
	"fmt"

	"vof/internal/model"
)

// history is everything generated to log one entity.
type history struct {
	Insert           string
	Actor, ActorName string // how the service reads who did it
	Own              string // reads the record's own name, or ""
	Changes          []change
}

// change is one logged field or link.
type change struct {
	Name          string // as written, such as assignee
	Before, After string // Go expressions that give *string
	Lookup        string // reads a linked record's name, or ""
	ID, OldID     string // the Go link values, for that lookup
	Optional      bool
	Same          string // the function that compares Before with After
}

// named adds the method that reads a record's name, and returns it.
func named(m *model.Model, e *model.Entity, get func(*model.Entity) *store) string {
	label := m.Label(e)
	if label == "" {
		return ""
	}
	method := exported(label) + "Text"
	s := get(e)
	s.Texts = append(s.Texts, linkMethod{Method: method, Query: fmt.Sprintf(
		"SELECT COALESCE(%s::text, '') FROM %s WHERE id = $1", ident(label), s.Table)})
	return method
}

// logs adds the history code to each logged entity that can change.
func logs(m *model.Model, byName map[string]*model.Entity, get func(*model.Entity) *store,
	use func(*model.Entity, *model.Entity) string) {
	for _, e := range m.Entities {
		if !e.Logs() {
			continue
		}
		s := get(e)
		s.LogsCreate = e.LogCreation && s.Create != nil
		s.LogsUpdate = len(e.Log) > 0 && s.Update != nil
		s.LogsDelete = e.LogDeletion && s.Delete != nil
		if !s.LogsCreate && !s.LogsUpdate && !s.LogsDelete {
			continue
		}
		h := &history{Insert: fmt.Sprintf("INSERT INTO %s (%s_id, actor_id, actor_name, record_name, action, field, "+
			"from_value, from_name, to_value, to_name) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)",
			snake(e.Name)+"_logs", snake(e.Name))}
		h.Own = named(m, e, get)
		if method := named(m, m.SignIn, get); method != "" {
			h.Actor, h.ActorName = use(e, m.SignIn), method
		}
		for _, l := range e.Log {
			one := change{Name: l.Name, Same: "sameText"}
			field := exported(l.Name)
			text := "logText"
			if l.Link != nil {
				field = exported(l.Name + "-id")
				target := byName[l.Link.Target]
				if method := named(m, target, get); method != "" {
					one.Lookup = use(e, target) + "." + method
					one.ID, one.OldID = "after."+field, "before."+field
					one.Optional = l.Link.Optional
				}
			} else if l.Field.Type == "decimal" {
				one.Same = "sameDecimalText"
			} else if l.Field.Type == "date" {
				text = "logDate"
			}
			one.Before = fmt.Sprintf("%s(before.%s)", text, field)
			one.After = fmt.Sprintf("%s(after.%s)", text, field)
			h.Changes = append(h.Changes, one)
		}
		s.Log = h
	}
}
