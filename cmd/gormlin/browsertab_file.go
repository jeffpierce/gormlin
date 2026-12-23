package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// loadedFile is the local file a tab's document was loaded from. A link in the
// address can be pointed elsewhere while the page stays on screen, so the
// agent's view of the tab is decided about this file, not about where the
// address leads later. Zero for a page that is no local file.
type loadedFile struct {
	named string // the path in the address
	path  string // where it led when the document committed, links followed
}

// loadedFileAt looks where address leads now. It touches the disk: call it
// without b.mu.
func loadedFileAt(address string) loadedFile {
	named, file, err := tools.FileURLPath(address)
	if !file || err != nil {
		return loadedFile{}
	}
	return loadedFile{named: named, path: tools.LocalFilePlace(named)}
}

// noteLoadedFileLocked keeps file for a document that just committed. An
// address that only moved within its document (a fragment) keeps the file
// recorded at the load. Caller holds b.mu.
func (b *browserWiring) noteLoadedFileLocked(tab *browserTabState, file loadedFile, document bool) {
	tab.documentStarted = false
	if !document && tab.loaded.named == file.named {
		return
	}
	tab.loaded = file
	if file.path != "" && b.log != nil {
		b.log.Info("browser tab local file recorded", "module", string(seam.ModuleBrowser), "receipt", true,
			"tab_id", tab.ID, "handle", tab.Handle, "cause", "document_commit", "through_link", file.path != file.named)
	}
}

// titleOfShownFile reports whether Title can be the shown document's own. After
// a local file is opened or left, the title is the previous page's until the
// new one reports its own; a tab restored at a local address has the title
// saved with it until its page loads.
func (t *browserTabState) titleOfShownFile() bool {
	if t.loaded.path == "" {
		if _, file, _ := tools.FileURLPath(t.URL); file {
			return false
		}
	}
	return t.titleFile == t.loaded.path
}
