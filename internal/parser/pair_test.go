package parser

import (
	"slices"
	"testing"
)

func TestPair(t *testing.T) {
	check := func(name string) Check { return Check{Name: name} }
	fail := func(name, message string) failLine { return failLine{name: name, message: message} }

	for name, test := range map[string]struct {
		checks []Check
		fails  []failLine
		want   []string // nil for an error
	}{
		"in order":        {[]Check{check(""), check("")}, []failLine{fail("", "1"), fail("", "2")}, []string{"1", "2"}},
		"by name":         {[]Check{check("A"), check("B")}, []failLine{fail("B", "b"), fail("A", "a")}, []string{"a", "b"}},
		"named check":     {[]Check{check("A")}, []failLine{fail("", "1")}, []string{"1"}},
		"named otherwise": {[]Check{check("")}, []failLine{fail("A", "1")}, []string{"1"}},
		"mixed":           {[]Check{check(""), check("B"), check("C")}, []failLine{fail("B", "b"), fail("", "1"), fail("", "2")}, []string{"1", "b", "2"}},
		"different names": {[]Check{check("A")}, []failLine{fail("B", "1")}, nil},
		"too few":         {[]Check{check(""), check("")}, []failLine{fail("", "1")}, nil},
		"too many":        {[]Check{check("")}, []failLine{fail("", "1"), fail("", "2")}, nil},
		"two of one name": {[]Check{check("A"), check("A")}, []failLine{fail("A", "1"), fail("", "2")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := pair("x", test.checks, test.fails)
			if test.want == nil {
				if err == nil {
					t.Fatal("want an error")
				}
				return
			}
			var got []string
			for _, c := range test.checks {
				got = append(got, c.Message)
			}
			if err != nil || !slices.Equal(got, test.want) {
				t.Fatalf("got %v %v, want %v", got, err, test.want)
			}
		})
	}
}
