package generate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"vof/internal/model"
	"vof/internal/parser"
)

// selfMethod saves a pair of two records of one kind.
type selfMethod struct {
	Method, Params, Args string
	Queries              []selfQuery
}

type selfQuery struct{ SQL, Args string }

// selfRequest is what "link ... to other ..." adds to a request.
type selfRequest struct {
	Inputs []input  // the other record, then each value the caller sends
	Musts  []string // handler lines: which of them go together
	Code   []string // service lines, run once the record is saved
	Method selfMethod
}

// otherKey is what the caller calls the other record, such as otherTaskId.
func otherKey(e *model.Entity) string { return lower("other-" + e.Name + "-id") }

func paramKey(field string) string { return lower("new-" + field) }

// setField is the pair's field that a "with" names.
func setField(j *model.SelfJoin, s parser.Set) parser.Field {
	return j.Pair.Fields[slices.IndexFunc(j.Pair.Fields, func(f parser.Field) bool { return f.Name == s.Field })]
}

// selfRequestOf works out the inputs, checks and saving for one link line.
// "id" is the Go expression for the request's own record.
func selfRequestOf(e *model.Entity, j *model.SelfJoin, id string) selfRequest {
	var out selfRequest
	other := exported("other-" + e.Name + "-id")
	table, one, two := selfTable(e)
	out.Inputs = append(out.Inputs, input{Name: other, JSON: otherKey(e), Kind: "number", Optional: true})
	need := func(when, missing, key string) {
		out.Musts = append(out.Musts, fmt.Sprintf(
			"if %sr.%s == nil {\n problems = append(problems, %q)\n }", when, missing, key+" is required"))
	}
	if !j.Optional {
		need("", other, otherKey(e))
	}

	var setup, values, columns, params, names, fields []string
	var both []string
	for _, s := range j.Sets {
		f := setField(j, s)
		column := ident(f.Name)
		local := "link" + exported(f.Name)
		kind := "string"
		value := strconv.Quote(s.Value)
		if s.Param {
			in := newInput(f)
			in.Name, in.JSON, in.Optional, in.Default = exported("new-"+f.Name), paramKey(f.Name), true, ""
			out.Inputs = append(out.Inputs, in)
			if j.Optional {
				need("r."+in.Name+" != nil && ", other, otherKey(e))
			}
			switch {
			case f.Default != nil:
				setup = append(setup, fmt.Sprintf("%s := %q", local, *f.Default),
					fmt.Sprintf("if in.%s != nil {\n %s = *in.%s\n }", in.Name, local, in.Name))
				value = local
			case f.Optional:
				value, kind = "in."+in.Name, "*string"
			default:
				value = "*in." + in.Name
				need("r."+other+" != nil && ", in.Name, in.JSON)
			}
		} else if f.Optional && f.Default == nil {
			kind = "string"
		}
		values, columns, fields = append(values, value), append(columns, column), append(fields, exported(f.Name))
		name := "set" + exported(f.Name)
		params, names = append(params, name+" "+kind), append(names, name)
		if len(f.BothWays) > 0 {
			var kept []string
			for _, v := range f.BothWays {
				kept = append(kept, quoteSQL(v))
			}
			both = append(both, fmt.Sprintf("$%d::text IN (%s)", len(values)+2, strings.Join(kept, ", ")))
		}
	}

	method := selfMethod{Method: "Link" + strings.Join(fields, ""),
		Params: strings.Join(append([]string{"one", "other int64"}, params...), ", "),
		Args:   strings.Join(append([]string{"one", "other"}, names...), ", ")}
	marks, sets, where := []string{"$1", "$2"}, []string{}, ""
	for i, c := range columns {
		marks = append(marks, fmt.Sprintf("$%d", i+3))
		sets = append(sets, c+" = EXCLUDED."+c)
	}
	// A value that reads the same both ways is stored once.
	if len(both) > 0 {
		pairs := &j.Pair
		kept := bothWays(pairs, "r")
		var same []string
		for i, c := range columns {
			same = append(same, fmt.Sprintf("r.%s = $%d::text", c, i+3))
		}
		identical := fmt.Sprintf("((%s) AND %s)", kept, strings.Join(same, " AND "))
		method.Queries = append(method.Queries, selfQuery{fmt.Sprintf(
			"DELETE FROM %s r WHERE r.%s = $2 AND r.%s = $1 AND ((%s) OR %s) AND NOT COALESCE(%s, false)",
			table, one, two, kept, strings.Join(both, " OR "), identical), method.Args})
		where = fmt.Sprintf(" WHERE NOT EXISTS (SELECT 1 FROM %s r WHERE r.%s = $2 AND r.%s = $1 AND %s)",
			table, one, two, identical)
	}
	conflict := "DO NOTHING"
	if len(sets) > 0 {
		conflict = "DO UPDATE SET " + strings.Join(sets, ", ")
	}
	typed := []string{"$1::bigint", "$2::bigint"}
	for i := range columns {
		typed = append(typed, fmt.Sprintf("$%d::text", i+3))
	}
	method.Queries = append(method.Queries, selfQuery{fmt.Sprintf(
		"INSERT INTO %s (%s) SELECT %s%s ON CONFLICT (%s, %s) %s", table,
		strings.Join(append([]string{one, two}, columns...), ", "), strings.Join(typed, ", "), where, one, two, conflict),
		method.Args})
	out.Method = method

	ends := []string{id, "*in." + other}
	if j.Reverse {
		slices.Reverse(ends)
	}
	out.Code = append(out.Code, fmt.Sprintf("if in.%s != nil {", other),
		fmt.Sprintf("found, err := s.store.Exists(ctx, *in.%s)", other),
		"if err != nil {\n return record, err\n }",
		fmt.Sprintf("if !found {\n return record, domain.Missing(%q)\n }", "the other "+words(e.Name)+" does not exist"))
	out.Code = append(out.Code, setup...)
	out.Code = append(out.Code, fmt.Sprintf("if err := s.store.%s(ctx, %s); err != nil {\n return record, err\n }",
		method.Method, strings.Join(append(ends, values...), ", ")), "}")
	return out
}

// grantSelf is the link any block of an update lets a caller make, or nil.
func grantSelf(u *model.Update) *model.SelfJoin {
	for _, g := range u.Grants {
		if g.Self != nil {
			return g.Self
		}
	}
	return nil
}
