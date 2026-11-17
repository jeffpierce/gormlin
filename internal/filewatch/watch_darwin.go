//go:build darwin

package filewatch

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// vnodeMask is what kqueue reports on the directory (an entry created,
// removed or renamed: a save by rename) and on each watched file (written,
// grown, renamed, deleted, or its modification time set: a save in place).
const vnodeMask = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_RENAME | unix.NOTE_DELETE | unix.NOTE_ATTRIB

// kqueue names no entry, so names are not compared on macOS.
func foldName(name string) string { return name }

type darwinWatcher struct {
	*notifier
	kq        int
	wake      [2]int         // pipe: Close writes, run reads
	dirFDs    []int          // one per directory, held for the watch
	files     []string       // the watched files' paths
	fileFDs   map[string]int // the watched files that exist now; owned by run
	closeOnce sync.Once
}

func start(dirs map[string]map[string]bool) (Watcher, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil, fmt.Errorf("filewatch: kqueue: %w", err)
	}
	unix.CloseOnExec(kq)
	w := &darwinWatcher{notifier: newNotifier(), kq: kq, wake: [2]int{-1, -1}, fileFDs: map[string]int{}}
	abort := func(err error) (Watcher, error) {
		w.release()
		if w.wake[1] >= 0 {
			unix.Close(w.wake[1])
		}
		return nil, err
	}
	if err := unix.Pipe(w.wake[:]); err != nil {
		return abort(fmt.Errorf("filewatch: pipe: %w", err))
	}
	unix.CloseOnExec(w.wake[0])
	unix.CloseOnExec(w.wake[1])
	if err := w.register(w.wake[0], unix.EVFILT_READ, 0); err != nil {
		return abort(err)
	}
	for dir, names := range dirs {
		fd, err := unix.Open(dir, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
		if err == nil {
			w.dirFDs = append(w.dirFDs, fd)
			err = w.register(fd, unix.EVFILT_VNODE, vnodeMask)
		}
		if err != nil {
			return abort(fmt.Errorf("filewatch: watch %s: %w", dir, err))
		}
		for name := range names {
			w.files = append(w.files, filepath.Join(dir, name))
		}
	}
	w.reopenFiles()
	go w.run()
	return w, nil
}

func (w *darwinWatcher) register(fd int, filter int16, fflags uint32) error {
	var change unix.Kevent_t
	unix.SetKevent(&change, fd, int(filter), unix.EV_ADD|unix.EV_CLEAR)
	change.Fflags = fflags
	if _, err := unix.Kevent(w.kq, []unix.Kevent_t{change}, nil, nil); err != nil {
		return fmt.Errorf("filewatch: kevent: %w", err)
	}
	return nil
}

// reopenFiles watches each file as it is now: a save by rename replaced the
// file the old descriptor watched. Closing a descriptor removes its event.
func (w *darwinWatcher) reopenFiles() {
	for path, fd := range w.fileFDs {
		unix.Close(fd)
		delete(w.fileFDs, path)
	}
	for _, path := range w.files {
		fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			continue // absent now; its creation changes the directory
		}
		if w.register(fd, unix.EVFILT_VNODE, vnodeMask) != nil {
			unix.Close(fd)
			continue
		}
		w.fileFDs[path] = fd
	}
}

func (w *darwinWatcher) run() {
	events := make([]unix.Kevent_t, 16)
	for {
		n, err := unix.Kevent(w.kq, nil, events, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			w.release()
			w.finish(fmt.Errorf("filewatch: kevent wait: %w", err))
			return
		}
		changed := false
		for _, event := range events[:n] {
			if int(event.Ident) == w.wake[0] {
				w.release()
				w.finish(nil)
				return
			}
			changed = true
		}
		if changed {
			w.reopenFiles()
			w.raise()
		}
	}
}

func (w *darwinWatcher) release() {
	for path, fd := range w.fileFDs {
		unix.Close(fd)
		delete(w.fileFDs, path)
	}
	for _, fd := range w.dirFDs {
		unix.Close(fd)
	}
	w.dirFDs = nil
	if w.wake[0] >= 0 {
		unix.Close(w.wake[0])
		w.wake[0] = -1
	}
	if w.kq >= 0 {
		unix.Close(w.kq)
		w.kq = -1
	}
}

// Close stops the watch and waits for run to close its descriptors.
func (w *darwinWatcher) Close() error {
	w.closeOnce.Do(func() {
		select {
		case <-w.done:
		default:
			_, _ = unix.Write(w.wake[1], []byte{0})
			<-w.done
		}
		unix.Close(w.wake[1])
	})
	return nil
}
