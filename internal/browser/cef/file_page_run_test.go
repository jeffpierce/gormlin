//go:build windows || darwin || linux

package cef

import (
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
)

// openedByGate is what a gate that checks nothing answers; it lists every
// entry of a folder.
func openedByGate(file *os.File, err error) (*localfile.Opened, error) {
	if err != nil {
		return nil, err
	}
	return &localfile.Opened{File: file, List: func() (localfile.Listing, error) {
		entries, err := file.ReadDir(-1)
		return localfile.Listing{Entries: entries}, err
	}}, nil
}

// Whose gate opened the document on screen, through the orders in which
// Chromium allows, loads and commits files. Browser 7 is tab 3.
func TestFilePageBelongsToTheRunWhoseGateOpenedIt(t *testing.T) {
	const browser, tab, url = 7, Handle(3), "file:///p/page.html"
	const sub, main = fileSubframe, fileMainFrame
	var table *fileScopeTable
	shown := func() string {
		run, _ := table.observe(tab, []string{url}, time.Now())
		return run
	}
	open := func(run string) {
		table.navigating(browser, main, run)
		table.loading(browser, run)
		table.committed(browser, tab, true, false)
	}
	for name, c := range map[string]struct {
		act  func()
		want string
	}{
		"this run's page":                        {func() { open("A") }, "A"},
		"its iframe and image":                   {func() { open("A"); table.navigating(browser, sub, "A"); table.loading(browser, "A") }, "A"},
		"the person's page":                      {func() { open("") }, ""},
		"the person's reload of this run's page": {func() { open("A"); open("") }, ""},
		"this run's reload of the person's page": {func() { open(""); open("A") }, "A"},
		"this run's load not on screen yet":      {func() { open(""); table.navigating(browser, main, "A"); table.loading(browser, "A") }, ""},
		"a load that failed":                     {func() { open(""); table.navigating(browser, main, "A"); table.committed(browser, tab, true, true) }, ""},
		"an iframe after the gate ended":         {func() { open("A"); table.navigating(browser, sub, "") }, ""},
		"an image after the gate ended":          {func() { open("A"); table.loading(browser, "") }, ""},
		"another run's image":                    {func() { open("A"); table.loading(browser, "B") }, ""},
		"allowed by the gate, loaded without it": {func() {
			table.navigating(browser, main, "A")
			table.loading(browser, "")
			table.committed(browser, tab, true, false)
		}, ""},
		"either of two loads could have committed": {func() { table.navigating(browser, main, ""); open("A") }, ""},
		"a new tab's blank page commits first": {func() {
			table.navigating(browser, main, "A")
			table.committed(browser, tab, false, false)
			table.loading(browser, "A")
			table.committed(browser, tab, true, false)
		}, "A"},
		"a commit nobody allowed": {func() { open("A"); table.committed(browser, tab, true, false) }, ""},
	} {
		table = &fileScopeTable{scopes: map[Handle]*fileScope{}, pages: map[int]filePage{browser: {}}, runs: map[int]filePageRun{}}
		if c.act(); shown() != c.want {
			t.Errorf("%s: opened by %q, want %q", name, shown(), c.want)
		}
	}

	// The old document's pixels are still the old document's, at one address.
	table = &fileScopeTable{scopes: map[Handle]*fileScope{}, pages: map[int]filePage{browser: {}}, runs: map[int]filePageRun{}}
	open("")
	shown()
	open("A")
	run, replaced := table.observe(tab, []string{url}, time.Now())
	if run != "A" || len(replaced) != 1 || replaced[0].URL != url || replaced[0].Run != "" {
		t.Fatalf("after a reload: opened by %q, replaced %+v", run, replaced)
	}
}

// What the gate answers decides whose the file is: a released gate is nobody.
func TestFileGateAnswerNamesTheRun(t *testing.T) {
	file := func(string, bool) (*localfile.Opened, error) { return openedByGate(os.Open(t.TempDir())) }
	for name, c := range map[string]struct {
		gate    FileNavigationGate
		allowed bool
		run     string
	}{
		"opened":   {file, true, "A"},
		"missing":  {func(string, bool) (*localfile.Opened, error) { return nil, fs.ErrNotExist }, true, "A"},
		"released": {func(string, bool) (*localfile.Opened, error) { return nil, nil }, true, ""},
		"refused":  {func(string, bool) (*localfile.Opened, error) { return nil, fs.ErrPermission }, false, ""},
		"none":     {nil, true, ""},
	} {
		fileScopes.mu.Lock()
		fileScopes.scopeLocked(91).gate, fileScopes.scopeLocked(91).run = c.gate, "A"
		fileScopes.mu.Unlock()
		if allowed, run := (filePage{opener: 91}).allowed("file:///p", false); allowed != c.allowed || run != c.run {
			t.Errorf("%s: allowed=%t run=%q", name, allowed, run)
		}
	}
	goCefFileScopeRetired(91)
}

func TestFileGateDistinguishesEmbeddedFrames(t *testing.T) {
	const id = 71717
	defer goCefFileScopeRetired(id)
	var resource bool
	new(Host).SetFileNavigationGate(id, "run", func(_ string, inside bool) (*localfile.Opened, error) {
		resource = inside
		return nil, fs.ErrPermission
	})
	if goCefFileNavigationAllowed(id, id, 0, fileSubframe, nil, 0) != 0 || !resource {
		t.Error("denied iframe treated as a main navigation")
	}
	if goCefFileNavigationAllowed(id, id, 0, fileMainFrame, nil, 0) != 0 || resource {
		t.Error("denied main page treated as a resource")
	}
}
