package pathid

import (
	"io/fs"
	"os"
)

// The At functions follow an entry of a folder that is open. They start at the
// folder itself: its name can lead to another folder by then, where an entry of
// the same name leads somewhere else.

// StatAt is where the entry name of dir leads, links followed: the operating
// system's own path for it and its metadata. A dangling link is an error that
// is fs.ErrNotExist.
func StatAt(dir *os.Root, name string) (string, fs.FileInfo, error) { return statAt(dir, name) }

// OpenAt opens what the entry name of dir leads to, links followed.
func OpenAt(dir *os.Root, name string) (*os.File, error) { return openAt(dir, name) }
