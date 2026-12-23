//go:build windows || darwin || linux

package cef

import "C"

import "time"

// filePageRun is whose gate opened the files one browser shows. A read may
// trust the picture on screen only when it is the same run's: a page loaded
// with no gate holding, or for an earlier run, was read by name, so nothing
// proves its bytes are the file a later check opens. "" is no run.
type filePageRun struct {
	shown string // the committed main document and every file it loaded
	// next is the same for main-frame navigations allowed and not committed
	// yet. Chromium does not say which of them a commit was, so when they
	// differ no run can claim the commit.
	next    string
	waiting bool
	// before is what shown was before the last commit; its files are dated as
	// replaced by the next observation.
	before   string
	replaced bool
}

// target is what a file: URL is about to load into (SHIM_FILE_*).
const (
	fileSubframe  = 0
	fileMainFrame = 1
)

// navigating records that run's gate allowed a file in a frame; run is "" when
// no gate held it. A file inside the document counts against the document.
func (t *fileScopeTable) navigating(browserID int, target int, run string) {
	switch target {
	case fileSubframe:
		t.loading(browserID, run)
	case fileMainFrame:
		t.mu.Lock()
		defer t.mu.Unlock()
		page := t.runs[browserID]
		if page.waiting && page.next != run {
			run = ""
		}
		page.next, page.waiting = run, true
		t.runs[browserID] = page
	}
}

// loading records a file the browser loads that run's gate opened, or none
// did. The document it belongs to can still be the one about to commit.
func (t *fileScopeTable) loading(browserID int, run string) {
	t.mu.Lock()
	page := t.runs[browserID]
	lost := ""
	if run == "" {
		lost = page.shown
	}
	if page.shown != run {
		page.shown = ""
	}
	if page.next != run {
		page.next = ""
	}
	t.runs[browserID] = page
	t.mu.Unlock()
	if h := getActiveHost(); h != nil && lost != "" {
		h.log.Info("cef.file_page.outside_gate", "module", moduleBrowser, "receipt", true, "browser_id", browserID,
			"operation_id", lost, "cause", "file_loaded_with_no_gate",
			"effect", "the page is no longer readable in project mode")
	}
}

// committed moves a browser's main frame to its next document. One that is no
// file is not what a file navigation waits for: a new tab's blank page often
// commits after its first navigation began. A failed navigation is nobody's:
// Chromium does not say what is left on screen.
func (t *fileScopeTable) committed(browserID int, handle Handle, file, failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	page, known := t.runs[browserID]
	if !known {
		return // it never opened a file
	}
	if owner := t.pages[browserID]; owner.handle != handle {
		owner.handle = handle // a tab a page opened: its first load came before its handle
		t.pages[browserID] = owner
	}
	page.before, page.replaced, page.shown = page.shown, true, ""
	if file {
		if page.waiting && !failed {
			page.shown = page.next
		}
		page.next, page.waiting = "", false
	}
	t.runs[browserID] = page
}

// replacedFile is a file a frame stopped showing, and whose gate opened it.
type replacedFile struct{ url, run string }

// observe records the files a browser's frames show now and returns the run
// whose gate opened all of them, and those they stopped showing. One that left
// between two observations is dated now, the latest it can have been on screen.
func (t *fileScopeTable) observe(handle Handle, files []string, now time.Time) (string, []ReplacedFile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(files) == 0 && t.scopes[handle] == nil {
		return "", nil
	}
	scope, page := t.scopeLocked(handle), filePageRun{}
	for id, owner := range t.pages {
		if owner.handle == handle {
			page = t.runs[id]
			if page.replaced {
				settled := page
				settled.before, settled.replaced = "", false
				t.runs[id] = settled
			}
			break
		}
	}
	left := page.shown
	if page.replaced {
		left = page.before
	}
	live := make(map[string]bool, len(files))
	for _, url := range files {
		live[url] = true
	}
	for url := range scope.live {
		// A new document at the same address replaced the old one too.
		if !live[url] || page.replaced {
			scope.replaced[replacedFile{url, left}] = now
		}
	}
	scope.live = live
	var replaced []ReplacedFile
	for file, at := range scope.replaced {
		if now.Sub(at) > replacedFileKeep {
			delete(scope.replaced, file)
			continue
		}
		replaced = append(replaced, ReplacedFile{URL: file.url, Run: file.run, At: at})
	}
	return page.shown, replaced
}

//export goCefFileMainCommitted
func goCefFileMainCommitted(browserID, handle, file, failed C.int) {
	fileScopes.committed(int(browserID), Handle(handle), file != 0, failed != 0)
	if h := getActiveHost(); h != nil {
		h.noteDocumentReplaced(Handle(handle))
	}
}
