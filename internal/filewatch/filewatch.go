// Package filewatch reports changes to named files through the operating
// system's change notification on the directories that hold them, so a
// caller waiting for a hand edit does nothing until one happens. A directory
// is watched rather than the file because editors save by writing a new file
// and renaming it over the old one.
package filewatch

import (
	"errors"
	"path/filepath"
	"sync"
)

// Watcher reports that a watched file may have changed.
type Watcher interface {
	// Changes is raised after a watched file was written, created, replaced
	// or removed; any number of changes before it is read are one raise.
	// Where the platform names the changed entry (Windows, Linux) only the
	// watched names raise it. Where it does not (macOS) any change to the
	// directory or a watched file does, and the caller compares the files.
	Changes() <-chan struct{}
	// Done is closed when the watch has stopped: after Close, or when the
	// notification failed, in which case Err says why.
	Done() <-chan struct{}
	Err() error
	// Close stops the watch and releases its handles. It waits for the
	// watching goroutine to finish.
	Close() error
}

// Watch watches the files at paths. Each file's directory must exist; the
// file itself need not.
func Watch(paths ...string) (Watcher, error) {
	if len(paths) == 0 {
		return nil, errors.New("filewatch: no file to watch")
	}
	dirs := map[string]map[string]bool{}
	for _, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		dir, name := filepath.Split(abs)
		dir = filepath.Clean(dir)
		if dirs[dir] == nil {
			dirs[dir] = map[string]bool{}
		}
		dirs[dir][foldName(name)] = true
	}
	return start(dirs)
}

// notifier is the part every platform shares: the coalescing change signal
// and the stop state.
type notifier struct {
	changes chan struct{}
	done    chan struct{}
	mu      sync.Mutex
	err     error
	once    sync.Once
}

func newNotifier() *notifier {
	return &notifier{changes: make(chan struct{}, 1), done: make(chan struct{})}
}

func (n *notifier) Changes() <-chan struct{} { return n.changes }
func (n *notifier) Done() <-chan struct{}    { return n.done }

func (n *notifier) Err() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.err
}

func (n *notifier) raise() {
	select {
	case n.changes <- struct{}{}:
	default:
	}
}

// finish records why the watch stopped (nil after Close) and closes Done.
func (n *notifier) finish(err error) {
	n.once.Do(func() {
		n.mu.Lock()
		n.err = err
		n.mu.Unlock()
		close(n.done)
	})
}
