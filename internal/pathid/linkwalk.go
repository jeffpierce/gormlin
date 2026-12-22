package pathid

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// One search for files with several names looks at this many entries, and for
// this long, at most. Reading a million entries takes a few seconds from
// memory; a caller that gets ErrLinkLimit has to refuse.
const (
	MaxLinkEntries = 1_000_000
	MaxLinkTime    = 15 * time.Second
)

// ErrLinkLimit ends a search that reached its limit.
var ErrLinkLimit = errors.New("the search for files with several names reached its limit")

// FileID names a file whatever its path. It is empty on Windows, where a file
// lists its own names (LinkPaths).
type FileID struct{ Volume, File uint64 }

// LinkedFile is a file with more than one name (hard links), seen at Path.
type LinkedFile struct {
	Path  string
	ID    FileID
	Names uint64
}

// LinkWalk goes through folders for files that have more than one name. The
// limits count for all its folders together. Links are not followed.
type LinkWalk struct {
	MaxEntries int
	MaxTime    time.Duration
	// Skip leaves a folder out; nil: none.
	Skip func(dir string) bool
	// Unreadable decides about a folder that cannot be listed or a file that
	// cannot be looked at: nil goes on without it. When not set, the search ends.
	Unreadable func(path string, err error) error

	Entries int
	started time.Time
}

// Files gives found every name of a file with several names in root, which may
// be a file itself. Several goroutines call found at once; its error ends the walk.
func (w *LinkWalk) Files(root string, found func(LinkedFile) error) error {
	if w.started.IsZero() {
		w.started = time.Now()
	}
	type item struct {
		path  string
		entry fs.DirEntry
	}
	var mu sync.Mutex
	var failed error
	stopped := func() error {
		mu.Lock()
		defer mu.Unlock()
		return failed
	}
	look := func(it item) {
		file, err := linkedFile(it.path, it.entry)
		if err == nil && file.Names > 1 {
			err = found(file)
		} else if err != nil && gone(err) {
			err = nil
		} else if err != nil {
			mu.Lock()
			err = w.unreadable(it.path, err)
			mu.Unlock()
		}
		if err != nil {
			mu.Lock()
			failed = cmp.Or(failed, err)
			mu.Unlock()
		}
	}
	// Asking about each file takes most of the time, above all on Windows.
	items := make(chan item, 256)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8) {
		workers.Go(func() {
			for it := range items {
				look(it)
			}
		})
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if gone(err) {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			return w.unreadable(path, err)
		}
		if w.Entries++; w.Entries > w.MaxEntries || time.Since(w.started) > w.MaxTime {
			return ErrLinkLimit
		}
		if entry.IsDir() {
			if w.Skip != nil && w.Skip(path) {
				return fs.SkipDir
			}
			return stopped()
		}
		if entry.Type()&fs.ModeSymlink == 0 {
			items <- item{path, entry}
		}
		return nil
	})
	close(items)
	workers.Wait()
	if failed != nil {
		return failed
	}
	return err
}

// Names is how many names (hard links) the file at path has. A link is not
// followed.
func Names(path string) (uint64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	file, err := linkedFile(path, fs.FileInfoToDirEntry(info))
	return file.Names, err
}

func (w *LinkWalk) unreadable(path string, err error) error {
	if w.Unreadable == nil {
		return err
	}
	return w.Unreadable(path, err)
}

// gone reports that an entry went away after its folder was listed.
func gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
