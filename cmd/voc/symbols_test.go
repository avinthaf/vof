package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSymbols(t *testing.T) {
	dir := t.TempDir()
	src := "one entity.task has title, one entity.user with fieldname reporter\none entity.task may have due as whenever\n"
	if err := os.WriteFile(filepath.Join(dir, "task.entity.vf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := symbols(dir, &out); err != nil {
		t.Fatal(err)
	}
	want := `[{"name":"task","plural":"tasks","members":[{"name":"title","kind":"field"},{"name":"reporter","kind":"link"}],"broken":true}]`
	if got := strings.TrimSpace(out.String()); got != want {
		t.Errorf("got %s", got)
	}
}
