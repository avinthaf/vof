// Command voc is the VOF compiler.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"vof/internal/generate"
	"vof/internal/model"
	"vof/internal/parser"
)

// moduleName reads the module line from an existing go.mod.
func moduleName(folder string) string {
	src, err := os.ReadFile(filepath.Join(folder, generate.ModFile))
	if err == nil {
		for _, line := range strings.Split(string(src), "\n") {
			if words := strings.Fields(line); len(words) > 1 && words[0] == "module" {
				return strings.Trim(words[1], `"`)
			}
		}
	}
	return "app"
}

const usage = `usage:
  voc check [folder]
  voc build [-out folder] [folder]
  voc migrate [-out folder] [folder]
  voc symbols [folder]
  voc erd [folder]`

// The diagram file keeps where you put each box. It defines nothing.
const diagramFile = "erd.vf"

func main() {
	if len(os.Args) < 2 || !slices.Contains([]string{"check", "build", "migrate", "symbols", "erd"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	command := os.Args[1]

	flags := flag.NewFlagSet(command, flag.ExitOnError)
	out := flags.String("out", "", "where build writes files (default: the project folder)")
	flags.Parse(os.Args[2:])
	if flags.NArg() > 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	root := "."
	if flags.NArg() == 1 {
		root = flags.Arg(0)
	}
	if *out == "" {
		*out = root
	}
	if command == "symbols" {
		if err := symbols(root, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if command == "erd" {
		if err := erd(root, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	var files []*parser.File
	var scenarios []*parser.Scenario
	failed := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		// The changes file answers "voc migrate". It defines nothing.
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".vf") || d.Name() == generate.ChangesFile || d.Name() == diagramFile {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".scenario.vf") {
			scenario, err := parser.ParseScenario(path, string(src))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				failed = true
				return nil
			}
			scenarios = append(scenarios, scenario)
			return nil
		}
		file, err := parser.Parse(path, string(src))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// A file that did not parse would cause false errors in the model.
	if failed {
		os.Exit(1)
	}
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "no entity files found")
		os.Exit(1)
	}

	m, warnings, err := model.Build(files)
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	err = m.AddScenarios(scenarios)
	for _, w := range m.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if command == "check" {
		fmt.Printf("%d files checked with no errors\n", len(files)+len(scenarios))
		return
	}

	if command == "migrate" {
		if err := migrate(*out, m, moduleName(*out), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	output, err := build(*out, m, moduleName(*out), os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := addDiagram(root, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if missing := generate.Untested(output); len(missing) > 0 {
		fmt.Printf("\nnot tested (%d):\n", len(missing))
		for _, line := range missing {
			fmt.Println("  " + line)
		}
	}
}
