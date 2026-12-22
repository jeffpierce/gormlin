// Package localfile is a local file as a page's gate hands it to the browser
// that shows it: open, so what was checked is what is shown.
package localfile

import (
	"io/fs"
	"os"
)

// Opened is a file or folder a gate opened and allowed.
type Opened struct {
	*os.File
	// List names what the page of a folder may show. A folder is never listed
	// without it: its entries are not checked by opening the folder.
	List func() (Listing, error)
}

// Listing is the entries of a folder that passed the same check as an entry
// the agent's file tools list, and a sentence on those that did not.
type Listing struct {
	Entries []fs.DirEntry
	Notice  string
}
