package parser

import (
	"strings"
	"unicode"
)

type token struct {
	text      string
	line, col int
}

// sentences splits a file into sentences of tokens.
// A line continues the one above when it is indented.
// It also continues after a comma, "has", "have" or "with".
func sentences(src string) [][]token {
	var all [][]token

	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		words := tokens(line, i+1)
		if n := len(all); n > 0 {
			last := all[n-1][len(all[n-1])-1].text
			indented := line[0] == ' ' || line[0] == '\t'
			if indented || last == "," || last == "has" || last == "have" || last == "with" {
				all[n-1] = append(all[n-1], words...)
				continue
			}
		}
		all = append(all, words)
	}
	return all
}

// tokens splits one line into words, commas, "=" and quoted text.
func tokens(line string, number int) []token {
	var out []token
	start, col, startCol := -1, 0, 0

	flush := func(end int) {
		if start >= 0 {
			out = append(out, token{line[start:end], number, startCol})
			start = -1
		}
	}
	quoted := false
	for i, r := range line {
		col++
		switch {
		case quoted:
			if r == '"' {
				quoted = false
				flush(i + 1)
			}
		case r == '"':
			flush(i)
			quoted, start, startCol = true, i, col
		case r == ',' || r == '=':
			flush(i)
			out = append(out, token{string(r), number, col})
		case unicode.IsSpace(r):
			flush(i)
		case start < 0:
			start, startCol = i, col
		}
	}
	flush(len(line))
	return out
}
