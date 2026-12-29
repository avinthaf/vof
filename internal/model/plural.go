package model

import (
	_ "embed"
	"strings"
)

//go:embed plurals.txt
var pluralList string

var irregular = func() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(pluralList, "\n") {
		if words := strings.Fields(line); len(words) == 2 && words[0] != "#" {
			out[words[0]] = words[1]
		}
	}
	return out
}()

// Plural gives the plural of an entity name. Only the last word changes.
func Plural(name string) string {
	head, word := "", name
	if i := strings.LastIndex(name, "-"); i >= 0 {
		head, word = name[:i+1], name[i+1:]
	}
	if p, ok := irregular[word]; ok {
		return head + p
	}
	n := len(word)
	switch {
	case n > 1 && word[n-1] == 'y' && !strings.ContainsRune("aeiou", rune(word[n-2])):
		return head + word[:n-1] + "ies"
	case strings.HasSuffix(word, "s"), strings.HasSuffix(word, "x"), strings.HasSuffix(word, "z"),
		strings.HasSuffix(word, "ch"), strings.HasSuffix(word, "sh"):
		return head + word + "es"
	}
	return head + word + "s"
}
