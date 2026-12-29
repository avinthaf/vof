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
// A line ending in a comma, "has", "have" or "with" continues on the next line.
func sentences(src string) [][]token {
	var all [][]token
	var current []token

	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		current = append(current, tokens(line, i+1)...)
		if last := current[len(current)-1].text; last == "," || last == "has" || last == "have" || last == "with" {
			continue
		}
		all = append(all, current)
		current = nil
	}
	if current != nil {
		all = append(all, current)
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
