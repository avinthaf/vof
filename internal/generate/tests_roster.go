package generate

import (
	"fmt"
	"strconv"

	"vof/internal/model"
)

// roster tests a list of a record's members.
func (w *writer) roster(one *model.Roster) {
	n, name := one.Name, exported(one.Name)
	key := func(parts ...any) string { return id(append([]any{"members", n}, parts...)...) }
	path := "/" + one.Group.Plural + "/%d/" + one.Member.Plural
	// A value other than the default shows the pair's own value is read.
	value := "new"
	for _, v := range one.Field.Values {
		if one.Field.Default == nil || v != *one.Field.Default {
			value = v
			break
		}
	}
	holding := &model.Membership{Pair: one.Pair, Group: one.Group.Name, Field: one.Field.Name, Value: value}

	// reach sets up the checks before "stop" to pass.
	reach := func(stop int, choose map[*model.Check]int) (*scene, *obj) {
		s := w.scene()
		group := s.new(one.Group.Name)
		s.keep(group)
		for check, side := range choose {
			s.choose[check] = side
		}
		for _, check := range one.Checks[:stop] {
			s.meetAs(check, group, true)
		}
		return s, group
	}
	// join adds n more members.
	join := func(s *scene, group *obj, n int) []*obj {
		var out []*obj
		for range n {
			member := s.new(one.Member.Name)
			s.pair(holding, group, member)
			out = append(out, member)
		}
		return out
	}
	get := func(s *scene, who string, group *obj, query string) string {
		return fmt.Sprintf("a.call(%s, \"GET\", fmt.Sprintf(%q, %s), nil)", who, path+query, s.ref(group))
	}

	s, group := reach(len(one.Checks), nil)
	member := join(s, group, 1)[0]
	s.add("got := %s.expect(200)", get(s, "me", group, ""))
	s.add("shown := \"\"\n\titems, _ := got.body[\"items\"].([]any)\n\tfor _, item := range items {\n\t\trow, _ := item.(map[string]any)\n\t\tif fmt.Sprintf(\"%%.0f\", row[\"id\"]) == fmt.Sprint(%s) {\n\t\t\tshown, _ = row[%q].(string)\n\t\t}\n\t}",
		s.ref(member), lower(one.Field.Name))
	s.add("if shown != %s {\n\t\tt.Errorf(\"got %%v\", got.body)\n\t}", strconv.Quote(value))
	w.test(s, name+"_Works", "Each member comes with their value.", true, key("works"))

	s, group = reach(len(one.Checks), nil)
	member = join(s, group, 1)[0]
	elsewhere := s.new(one.Group.Name)
	stranger := join(s, elsewhere, 1)[0]
	alone := s.new(one.Member.Name)
	s.keep(alone)
	s.add("got := %s.expect(200).ids()", get(s, "me", group, ""))
	s.add("if !slices.Contains(got, %s) || slices.Contains(got, %s) || slices.Contains(got, %s) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}",
		s.ref(member), s.ref(stranger), s.ref(alone))
	w.test(s, name+"_OnlyMembers", "Other people are left out.", true, key("others"))

	s, group = reach(len(one.Checks), nil)
	join(s, group, 2)
	s.add("got := %s.expect(200).ids()", get(s, "me", group, ""))
	s.add("sorted := slices.Clone(got)\n\tslices.Sort(sorted)\n\tslices.Reverse(sorted)")
	s.add("if len(got) < 2 || !slices.Equal(got, sorted) {\n\t\tt.Errorf(\"listed %%v\", got)\n\t}")
	w.test(s, name+"_NewestFirst", "The newest come first.", true, key("order"))

	if one.Max < 2 {
		w.cannot(key("cursor"), "pages of one are not tried yet")
	} else {
		s, group = reach(len(one.Checks), nil)
		join(s, group, 3)
		s.add("first := %s.expect(200)", get(s, "me", group, "?pageSize=2"))
		s.add("cursor, _ := first.body[\"nextCursor\"].(string)")
		s.add("rest := a.call(me, \"GET\", fmt.Sprintf(%q, %s)+cursor, nil).expect(200)", path+"?pageSize=2&cursor=", s.ref(group))
		s.add("seen := append(first.ids(), rest.ids()...)")
		s.add("slices.Sort(seen)")
		s.add("if len(first.ids()) != 2 || len(rest.ids()) == 0 || len(slices.Compact(seen)) != len(first.ids())+len(rest.ids()) {\n\t\tt.Errorf(\"pages held %%v\", seen)\n\t}")
		w.test(s, name+"_Pages", "The next page follows on, with no repeats.", true, key("cursor"))
	}

	s, group = reach(len(one.Checks), nil)
	s.add("%s.expect(200)", get(s, "me", group, fmt.Sprintf("?pageSize=%d", one.Max)))
	s.add("%s.expect(400)", get(s, "me", group, fmt.Sprintf("?pageSize=%d", one.Max+1)))
	w.test(s, name+"_PageTooBig", "More than the most allowed.", true, key("most"))

	s, group = reach(len(one.Checks), nil)
	join(s, group, one.Default+1)
	s.add("got := %s.expect(200).ids()", get(s, "me", group, ""))
	s.add("if len(got) != %d {\n\t\tt.Errorf(\"a page held %%d\", len(got))\n\t}", one.Default)
	w.test(s, name+"_DefaultPage", "Without a size, the usual number comes back.", true, key("default"))

	for i, check := range one.Checks {
		for j := range check.Or {
			s, group := reach(len(one.Checks), map[*model.Check]int{check: j + 1})
			s.add("%s.expect(200)", get(s, "me", group, ""))
			w.test(s, name+"_"+optionName(check.Any()[j+1]), "This way of passing works too.", true, key("or", i, j+1))
		}
		w.outsiders(check, name, key, i, func() (*scene, *obj, string, bool) {
			s, group := reach(i, nil)
			return s, group, get(s, "me", group, ""), true
		})
	}

	s, group = reach(len(one.Checks), nil)
	s.add("%s.expect(401)", get(s, "nil", group, ""))
	w.test(s, name+"_SignedOut", "Signed out is refused.", false, key("signed-out"))
}
