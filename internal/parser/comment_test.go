package parser

import "testing"

func TestUncomment(t *testing.T) {
	for src, want := range map[string]string{
		"a\n# b\nc":            "a\n\nc",
		"/*\na\n*/\nb":         "\n\n\nb",
		"  /* a */\nb":         "\nb",
		"a\n  /*\n  b */\nc":   "a\n\n\nc",
		"x = \"/*\"\n*/":       "x = \"/*\"\n*/",
		"/*\nnever closed":     "/*\nnever closed",
		"/*/\na\n*/\nb":        "\n\n\nb",
		"/* one */\n/*\n*/\nz": "\n\n\nz",
	} {
		if got := Uncomment(src); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
}
