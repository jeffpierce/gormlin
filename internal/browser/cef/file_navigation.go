//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
)

// FileNavigationGate decides one file: URL a frame is about to open, or
// (resource) an image, style or script a page is about to load. An allowed
// file comes back open and the page is served from it (file_serve.go); a
// missing one is an fs.ErrNotExist error. No file and no error: the gate no
// longer holds, and Chromium loads the file itself.
// It runs on CEF's UI or IO thread inside the callback that asks, so it must
// not wait on those threads or call back into the Host.
type FileNavigationGate func(url string, resource bool) (*os.File, error)

// replacedFileKeep bounds how long a file a frame stopped showing is
// remembered; it covers the longest capture plus the picture's own lag.
const replacedFileKeep = 30 * time.Second

// fileScopes holds, per live browser, the gate an agent's Project-mode action
// set and the local files its frames show. Package-level because exactly one
// Host runs per process (see activeHost).
var fileScopes = fileScopeTable{scopes: map[Handle]*fileScope{}, pages: map[int]filePage{}}

type fileScopeTable struct {
	mu     sync.Mutex
	scopes map[Handle]*fileScope
	pages  map[int]filePage // by native browser id, for the IO thread
}

// filePage is a browser that opened a local file: its own handle (0 for a
// popup window) and its opener's.
type filePage struct{ handle, opener Handle }

type fileScope struct {
	gate     FileNavigationGate
	live     map[string]bool
	replaced map[string]time.Time
}

func (t *fileScopeTable) scopeLocked(handle Handle) *fileScope {
	scope := t.scopes[handle]
	if scope == nil {
		scope = &fileScope{live: map[string]bool{}, replaced: map[string]time.Time{}}
		t.scopes[handle] = scope
	}
	return scope
}

// observe records the files a browser's frames show now and returns those they
// stopped showing. One that left between two observations is dated now, the
// latest it can have been on screen.
func (t *fileScopeTable) observe(handle Handle, files []string, now time.Time) []ReplacedFile {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(files) == 0 && t.scopes[handle] == nil {
		return nil
	}
	scope := t.scopeLocked(handle)
	live := make(map[string]bool, len(files))
	for _, url := range files {
		live[url] = true
	}
	for url := range scope.live {
		if !live[url] {
			scope.replaced[url] = now
		}
	}
	scope.live = live
	var replaced []ReplacedFile
	for url, at := range scope.replaced {
		if now.Sub(at) > replacedFileKeep {
			delete(scope.replaced, url)
			continue
		}
		replaced = append(replaced, ReplacedFile{URL: url, At: at})
	}
	return replaced
}

func (t *fileScopeTable) gate(handle Handle) FileNavigationGate {
	t.mu.Lock()
	defer t.mu.Unlock()
	if scope := t.scopes[handle]; scope != nil {
		return scope.gate
	}
	return nil
}

// SetFileNavigationGate has gate decide every file: URL a frame of this
// browser, or of a popup its page opens, is about to load: a followed link, a
// script, history or an iframe alike, and every file its pages load as an
// image, style or script. nil removes it.
func (h *Host) SetFileNavigationGate(handle Handle, gate FileNavigationGate) {
	fileScopes.mu.Lock()
	defer fileScopes.mu.Unlock()
	if gate == nil && fileScopes.scopes[handle] == nil {
		return
	}
	fileScopes.scopeLocked(handle).gate = gate
}

// CopyFileNavigationGate gives a tab an agent just opened the gate of the tab
// it was opened from, before the new tab loads anything.
func (h *Host) CopyFileNavigationGate(from, to Handle) {
	h.SetFileNavigationGate(to, fileScopes.gate(from))
}

// SetFileNavigationGate gates this headless browser (Host.SetFileNavigationGate).
func (s *AgentSession) SetFileNavigationGate(gate FileNavigationGate) {
	s.host.SetFileNavigationGate(s.handle, gate)
}

func isFileURL(url string) bool {
	url = strings.ToLower(url)
	return strings.HasPrefix(url, "file:") || strings.HasPrefix(url, "view-source:file:")
}

//export goCefFileNavigationAllowed
func goCefFileNavigationAllowed(browserID, handle, opener C.int, raw *C.ushort, rawLen C.int) C.int {
	page := filePage{handle: Handle(handle), opener: Handle(opener)}
	fileScopes.mu.Lock()
	fileScopes.pages[int(browserID)] = page // before the page can ask for anything
	fileScopes.mu.Unlock()
	return page.allowed(decodeUTF16(raw, rawLen), false)
}

//export goCefFileResourceAllowed
func goCefFileResourceAllowed(browserID C.int, raw *C.ushort, rawLen C.int) C.int {
	fileScopes.mu.Lock()
	page := fileScopes.pages[int(browserID)]
	fileScopes.mu.Unlock()
	return page.allowed(decodeUTF16(raw, rawLen), true)
}

// gate is the page's own gate, or its opener's, and whose it is.
func (p filePage) gate() (FileNavigationGate, Handle) {
	if gate := fileScopes.gate(p.handle); gate != nil {
		return gate, p.handle
	}
	return fileScopes.gate(p.opener), p.opener
}

func (p filePage) allowed(url string, resource bool) C.int {
	gate, owner := p.gate()
	if gate == nil {
		return 1
	}
	started := time.Now()
	file, err := gate(url, resource)
	if file != nil {
		_ = file.Close()
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return 1
	}
	if h := getActiveHost(); h != nil {
		effect := "navigation_cancelled_page_unchanged"
		if resource {
			effect = "resource_not_loaded"
		}
		h.log.Info("cef.file_navigation.refused", "module", moduleBrowser, "receipt", true,
			"handle", int(p.handle), "gate_handle", int(owner), "cause", "project_read_boundary",
			"effect", effect, "decision_us", time.Since(started).Microseconds())
	}
	return 0
}

//export goCefFileFramesChanged
func goCefFileFramesChanged(handle C.int) {
	if _, err := captureDocumentOnUI(Handle(handle)); err != nil {
		// Nothing can be named now, so nothing counts as still shown.
		fileScopes.observe(Handle(handle), nil, time.Now())
	}
}

//export goCefFileScopeRetired
func goCefFileScopeRetired(handle C.int) {
	fileScopes.mu.Lock()
	delete(fileScopes.scopes, Handle(handle))
	for id, page := range fileScopes.pages {
		if page.handle == Handle(handle) || page.handle == 0 && page.opener == Handle(handle) {
			delete(fileScopes.pages, id)
		}
	}
	fileScopes.mu.Unlock()
}
