package fs

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const templateFolder = "{{cookiecutter.name}}"

func writeBraceTree(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, name := range []string{
		templateFolder + "/main.py", templateFolder + "/notes.md", templateFolder + "/data.txt",
		"plain/main.py", "a/x.go", "b/x.go", "{a}/x.go", "{b}/x.go", "one{two.txt",
	} {
		target := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("needle"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// braceHits runs one fs action and returns the matched files, relative and sorted.
func braceHits(t *testing.T, action, directory, glob string) ([]string, error) {
	t.Helper()
	run, params, rows, key := List, map[string]interface{}{"pattern": glob, "directory": directory}, "files", "path"
	if action == "search" {
		run, params, rows, key = Search, map[string]interface{}{"pattern": "needle", "glob": glob, "directory": directory}, "matches", "file"
	}
	result, err := run(context.Background(), params)
	if err != nil {
		return nil, err
	}
	hits := []string{}
	found, _ := resultMap(t, result.Content)[rows].([]interface{})
	for _, row := range found {
		relative, err := filepath.Rel(directory, row.(map[string]interface{})[key].(string))
		if err != nil {
			t.Fatal(err)
		}
		hits = append(hits, filepath.ToSlash(relative))
	}
	slices.Sort(hits)
	return hits, nil
}

func TestBraceGroupWithoutCommaIsPlainText(t *testing.T) {
	directory := writeBraceTree(t)
	python, markdown := templateFolder+"/main.py", templateFolder+"/notes.md"
	cases := []struct {
		glob string
		want []string
	}{
		{"{{cookiecutter.name}}/*.py", []string{python}},
		{"{{cookiecutter.name}}/*.{py,md}", []string{python, markdown}},
		{"{{{cookiecutter.name}},plain}/*.py", []string{"plain/main.py", python}},
		{"{{a,b}}/*.go", []string{"{a}/x.go", "{b}/x.go"}},
		{"{a,b}/*.go", []string{"a/x.go", "b/x.go"}},
	}
	for _, action := range []string{"search", "list"} {
		for _, test := range cases {
			got, err := braceHits(t, action, directory, test.glob)
			slices.Sort(test.want)
			if err != nil || !slices.Equal(got, test.want) {
				t.Errorf("%s %q = %q, %v; want %q", action, test.glob, got, err, test.want)
			}
		}
	}
}

func TestEscapedBraceIsPlainText(t *testing.T) {
	directory := writeBraceTree(t)
	python, markdown := templateFolder+"/main.py", templateFolder+"/notes.md"
	cases := []struct {
		glob string
		want []string
	}{
		{`\{\{cookiecutter.name\}\}/*.py`, []string{python}},
		{`\{\{cookiecutter.name\}\}/*.{py,md}`, []string{python, markdown}},
		{`\{{a,b}\}/*.go`, []string{"{a}/x.go", "{b}/x.go"}},
		{`one\{two.txt`, []string{"one{two.txt"}},
	}
	for _, test := range cases {
		got, err := braceHits(t, "search", directory, test.glob)
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("search %q = %q, %v; want %q", test.glob, got, err, test.want)
		}
		// On Windows list reads every backslash as a path separator.
		if runtime.GOOS == "windows" {
			continue
		}
		got, err = braceHits(t, "list", directory, test.glob)
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("list %q = %q, %v; want %q", test.glob, got, err, test.want)
		}
	}
	if runtime.GOOS == "windows" {
		if got, err := braceHits(t, "list", directory, cases[0].glob); err != nil || len(got) != 0 {
			t.Errorf("list %q = %q, %v; want no files: the backslashes are separators", cases[0].glob, got, err)
		}
	}
}

// A native Windows path may put a separator right before a brace group.
func TestWindowsSeparatorBeforeBraceGroupStaysASeparator(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a backslash is a separator only on Windows")
	}
	parent := t.TempDir()
	directory := filepath.Join(parent, "src")
	if err := os.Rename(writeBraceTree(t), directory); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"search", "list"} {
		for glob, want := range map[string][]string{
			`src\{a,b}\*.go`:                 {"src/a/x.go", "src/b/x.go"},
			`{src\,missing\}a/*.go`:          {"src/a/x.go"},
			`src\{{cookiecutter.name}}\*.py`: {"src/" + templateFolder + "/main.py"},
		} {
			got, err := braceHits(t, action, parent, glob)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s %q = %q, %v; want %q", action, glob, got, err, want)
			}
		}
	}
}

func TestBraceErrorsAreKept(t *testing.T) {
	directory := t.TempDir()
	for _, action := range []string{"search", "list"} {
		for glob, want := range map[string]string{
			"{one,two":                 "brace groups must be closed",
			"{one,{two}":               "brace groups must be closed",
			"one}":                     "unmatched closing brace",
			"{one}}":                   "unmatched closing brace",
			"{one,}":                   "brace alternatives cannot be empty",
			"{{one},,two}":             "brace alternatives cannot be empty",
			strings.Repeat("{a,b}", 7): "brace expansion exceeds 64 alternatives",
		} {
			if _, err := braceHits(t, action, directory, glob); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %q error = %v, want %q", action, glob, err, want)
			}
		}
	}
}
