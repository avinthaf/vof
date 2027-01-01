package generate

import (
	"fmt"
	"slices"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// reaction is everything generated for one "when" file.
type reaction struct {
	Method, File, Key string // CreateNotice, create_notice, create-notice
	Target            string // Notification
	Var               string // the target's store
	Event             []eventField
	Deps              []dep
	Skips             []string // Go conditions that mean "do nothing"
	Sets              []setValue
	Insert, Args      string
	Fields            []string // record fields, in column order
	Clock             bool     // a default needs the time
}

type eventField struct{ Name, Type, JSON string }

type setValue struct{ Code string }

// trigger is the code a request runs to save an event.
type trigger struct {
	Method, Key string
	When        string // Go: the watched value is set
	Changed     string // Go: it differs from "before", for updates
	Capture     []string
}

// sourceKey names a saved value, such as ReporterName.
func sourceKey(s model.Source) string {
	switch {
	case s.IsLink():
		return exported(s.Link.Name + "-id")
	case s.Through:
		return exported(s.Link.Name) + exported(s.Field.Name)
	}
	return exported(s.Field.Name)
}

// present is Go that says a watched value is filled in.
func present(s model.Source) string {
	field := "record." + sourceKey(s)
	switch {
	case s.IsLink() && s.Link.Optional:
		return field + " != nil"
	case s.IsLink():
		return "true"
	case s.Field.Optional && (s.Field.Type == "text" || s.Field.Type == "email"):
		return field + ` != nil && *` + field + ` != ""`
	case s.Field.Optional:
		return field + " != nil"
	}
	return "true"
}

// different is Go that says a watched value changed.
func different(s model.Source) string {
	name := sourceKey(s)
	old, now := "before."+name, "record."+name
	optional := s.IsLink() && s.Link.Optional || !s.IsLink() && s.Field.Optional
	isTime := !s.IsLink() && (s.Field.Type == "date" || s.Field.Type == "datetime")
	isDecimal := !s.IsLink() && s.Field.Type == "decimal"
	switch {
	case optional && isDecimal:
		return fmt.Sprintf("(%s == nil || !sameDecimal(*%s, *%s))", old, old, now)
	case isDecimal:
		return fmt.Sprintf("!sameDecimal(%s, %s)", old, now)
	case optional && isTime:
		return fmt.Sprintf("(%s == nil || !%s.Equal(*%s))", old, old, now)
	case optional:
		return fmt.Sprintf("(%s == nil || *%s != *%s)", old, old, now)
	case isTime:
		return fmt.Sprintf("!%s.Equal(%s)", old, now)
	}
	return fmt.Sprintf("%s != %s", old, now)
}

// react adds the event capture to the requests and builds each worker handler.
func react(m *model.Model, stores map[string]*store, byName map[string]*model.Entity,
	get func(*model.Entity) *store, use func(*model.Entity, *model.Entity) string) []*reaction {
	var out []*reaction
	for _, r := range m.Reactions {
		on, create := r.On, r.Create
		target := get(create)
		one := &reaction{Method: exported(r.Name), File: snake(r.Name), Key: r.Name,
			Target: target.Name, Var: target.Var}

		// Every value the worker reads is saved with the event.
		var saved []model.Source
		keep := func(s model.Source) string {
			if !slices.ContainsFunc(saved, func(o model.Source) bool { return sourceKey(o) == sourceKey(s) }) {
				saved = append(saved, s)
			}
			return "event." + sourceKey(s)
		}

		for _, c := range r.Compares {
			left, right := keep(c.Left), keep(c.Right)
			same := left + " == " + right
			if c.Left.IsLink() {
				same = fmt.Sprintf("sameID(%s, %s)", left, right)
			}
			// Skip when the check is false.
			if !c.Not {
				same = "!(" + same + ")"
			}
			one.Skips = append(one.Skips, same)
		}

		need := func(other *model.Entity) string {
			s := get(other)
			s.Exists = true
			if !slices.ContainsFunc(one.Deps, func(d dep) bool { return d.Var == s.Var }) {
				one.Deps = append(one.Deps, dep{s.Var, s.Name})
			}
			return s.Var
		}

		var columns, places []string
		column := func(col, name string) {
			columns = append(columns, col)
			places = append(places, fmt.Sprintf("$%d", len(columns)))
			one.Fields = append(one.Fields, name)
		}
		set := func(code string) { one.Sets = append(one.Sets, setValue{code}) }

		for _, v := range r.Values {
			if v.Link != nil {
				name := exported(v.Link.Name + "-id")
				column(snake(v.Link.Name)+"_id", name)
				from := keep(*v.From)
				dep := need(byName[v.Link.Target])
				value := "*" + from
				if v.Link.Optional {
					value = from
				}
				code := fmt.Sprintf(`if %s != nil {
					// The record may have been deleted since the event.
					found, err := s.%s.Exists(ctx, *%s)
					if err != nil {
						return err
					}
					if !found {
						return nil
					}
					record.%s = %s
				}`, from, dep, from, name, value)
				if !v.Link.Optional {
					code = fmt.Sprintf("if %s == nil {\nreturn nil\n}\n", from) + code
				}
				set(code)
				continue
			}
			name := exported(v.Field.Name)
			column(ident(v.Field.Name), name)
			var parts []string
			for _, p := range v.Parts {
				if p.Source == nil {
					parts = append(parts, fmt.Sprintf("%q", p.Plain))
				} else {
					parts = append(parts, keep(*p.Source))
				}
			}
			value := strings.Join(parts, " + ")
			if value == "" {
				value = `""`
			}
			if v.Field.Optional {
				value = "new(" + value + ")"
			}
			set("record." + name + " = " + value)
		}

		// Fields the file leaves alone still get their defaults.
		for _, f := range create.Fields {
			if newInput(f).Default == "" || slices.ContainsFunc(r.Values, func(v model.Value) bool {
				return v.Field != nil && v.Field.Name == f.Name
			}) {
				continue
			}
			value := newInput(f).Default
			one.Clock = one.Clock || f.Type == "datetime"
			if f.Optional {
				value = "new(" + value + ")"
			}
			column(ident(f.Name), exported(f.Name))
			set("record." + exported(f.Name) + " = " + value)
		}

		one.Insert = fmt.Sprintf("INSERT INTO %s DEFAULT VALUES RETURNING id", target.Table)
		if len(columns) > 0 {
			one.Insert = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) RETURNING id",
				target.Table, strings.Join(columns, ", "), strings.Join(places, ", "))
		}
		target.Inserts = append(target.Inserts, one)

		// Capture, run by the requests that change the watched entity.
		watch := r.Watch
		t := &trigger{Method: one.Method, Key: one.Key, When: present(watch), Changed: different(watch)}
		for _, s := range saved {
			key := sourceKey(s)
			switch {
			case s.IsLink():
				one.Event = append(one.Event, eventField{key, "*int64", lower(s.Link.Name + "-id")})
				value := "record." + key
				if !s.Link.Optional {
					value = "&record." + key
				}
				t.Capture = append(t.Capture, fmt.Sprintf("event.%s = %s", key, value))
			case s.Through:
				one.Event = append(one.Event, eventField{key, "string", key})
				other := byName[s.Link.Target]
				holder := get(other)
				method := exported(s.Field.Name) + "Text"
				holder.Texts = append(holder.Texts, linkMethod{Method: method, Query: textQuery(holder, s.Field)})
				dep := use(on, other)
				id := "record." + exported(s.Link.Name+"-id")
				code := fmt.Sprintf(`event.%s, err = s.%s.%s(ctx, %s%s)
					if err != nil {
						return record, err
					}`, key, dep, method, map[bool]string{true: "*"}[s.Link.Optional], id)
				code = "{\nvar err error\n" + code + "\n}"
				if s.Link.Optional {
					code = fmt.Sprintf("if %s != nil %s", id, code)
				}
				t.Capture = append(t.Capture, code)
			default:
				one.Event = append(one.Event, eventField{key, "string", lower(s.Field.Name)})
				t.Capture = append(t.Capture, fmt.Sprintf("event.%s = asText(record.%s)", key, key))
			}
		}
		owner := get(on)
		owner.Triggers = append(owner.Triggers, t)
		owner.Tx = true
		out = append(out, one)
	}

	// Only requests that can set the watched value need the code.
	for _, r := range m.Reactions {
		s := get(r.On)
		if s.Create != nil {
			s.Create.Tx = true
		}
	}
	return out
}

func textQuery(s *store, f *parser.Field) string {
	return fmt.Sprintf("SELECT COALESCE(%s::text, '') FROM %s WHERE id = $1", ident(f.Name), s.Table)
}
