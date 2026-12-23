package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// The host records the file at the commit and keeps it while the document
// stays, and never pairs one page's title with another page's file.
func TestTabKeepsTheFileItsDocumentWasLoadedFrom(t *testing.T) {
	b, _ := secureProbe(t)
	b.adapter = &cefBrowserHost{host: &cef.Host{}}
	b.activeHandle, b.activeTabID = 1, "normal"
	b.tabs[1].Private, b.tabs[1].AgentReadable = true, true // no library save
	folder := t.TempDir()
	address := "file:///" + strings.TrimPrefix(filepath.ToSlash(filepath.Join(folder, "page", "index.html")), "/")
	put := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(folder, text), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, text, "index.html"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("first")
	put("second")
	link := filepath.Join(folder, "page")
	point := func(target string) {
		t.Helper()
		_ = os.Remove(link)
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(folder, target)).CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v: %s", err, out)
			}
		} else if err := os.Symlink(filepath.Join(folder, target), link); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(url string) {
		b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventLoadStart})
		b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventAddress, Address: url})
	}
	title := func(text string) { b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventTitle, Title: text}) }
	check := func(step, file, title string) {
		t.Helper()
		want := ""
		if file != "" {
			want = tools.LocalFilePlace(filepath.Join(folder, file, "index.html"))
		}
		var tab browsertools.TabInfo
		for _, one := range b.listToolTabs().Tabs {
			if one.ID == "normal" {
				tab = one
			}
		}
		b.mu.Lock()
		seen := b.observationLocked()
		b.mu.Unlock()
		if tab.File != want || seen.File != want || tab.Title != title || seen.Title != title {
			t.Errorf("%s: tab %q %q, receipt %q %q, want %q %q", step, tab.File, tab.Title, seen.File, seen.Title, want, title)
		}
	}

	point("first")
	commit(address)
	check("before its title", "first", "")
	title("First")
	check("loaded", "first", "First")
	point("second")
	check("link moved", "first", "First")
	b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventAddress, Address: address + "#part"})
	check("fragment", "first", "First")
	commit(address)
	check("reload", "second", "")
	title("Second")
	check("reloaded", "second", "Second")
	b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventLoadError, LoadError: cef.LoadErrorInfo{Code: netErrAborted, URL: "https://x.test/"}})
	check("aborted load", "second", "Second")
	commit("https://x.test/")
	check("left", "", "")
	title("X")
	check("web page", "", "X")
}
