//go:build linux

package filewatch

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// changeMask is what inotify reports on the directory: a file closed after
// writing (a save in place), an entry moved in or out (a save by rename), an
// entry created or deleted, and a file's attributes (its modification time
// set by hand).
const changeMask = unix.IN_CLOSE_WRITE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM |
	unix.IN_CREATE | unix.IN_DELETE | unix.IN_ATTRIB

// Linux file names compare exactly.
func foldName(name string) string { return name }

type linuxWatcher struct {
	*notifier
	file      *os.File // the inotify descriptor, read through the runtime poller
	names     map[int32]map[string]bool
	paths     map[int32]string
	closing   atomic.Bool
	closeOnce sync.Once
}

func start(dirs map[string]map[string]bool) (Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("filewatch: inotify: %w", err)
	}
	w := &linuxWatcher{notifier: newNotifier(), names: map[int32]map[string]bool{}, paths: map[int32]string{}}
	for path, names := range dirs {
		wd, err := unix.InotifyAddWatch(fd, path, changeMask|unix.IN_ONLYDIR)
		if err != nil {
			unix.Close(fd)
			return nil, fmt.Errorf("filewatch: watch %s: %w", path, err)
		}
		w.names[int32(wd)], w.paths[int32(wd)] = names, path
	}
	// A nonblocking descriptor is read through the runtime poller, so Close
	// ends a blocked Read without any timer.
	w.file = os.NewFile(uintptr(fd), "inotify")
	go w.run()
	return w, nil
}

func (w *linuxWatcher) run() {
	buf := make([]byte, 64<<10)
	for {
		n, err := w.file.Read(buf)
		if err != nil {
			if w.closing.Load() || errors.Is(err, os.ErrClosed) {
				w.finish(nil)
			} else {
				w.finish(fmt.Errorf("filewatch: read inotify: %w", err))
			}
			return
		}
		if err := w.collect(buf[:n]); err != nil {
			w.finish(err)
			return
		}
	}
}

// collect raises Changes when an event names a watched file or events were
// lost, and fails when a watched directory went away.
func (w *linuxWatcher) collect(buf []byte) error {
	for offset := 0; offset+unix.SizeofInotifyEvent <= len(buf); {
		event := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
		start := offset + unix.SizeofInotifyEvent
		end := start + int(event.Len)
		if end > len(buf) {
			break
		}
		name := strings.TrimRight(string(buf[start:end]), "\x00")
		offset = end
		switch {
		case event.Mask&unix.IN_Q_OVERFLOW != 0:
			w.raise()
		case event.Mask&unix.IN_IGNORED != 0:
			return fmt.Errorf("filewatch: %s is no longer watched (removed or unmounted)", w.paths[event.Wd])
		case w.names[event.Wd][foldName(name)]:
			w.raise()
		}
	}
	return nil
}

// Close stops the watch and waits for its reader to finish.
func (w *linuxWatcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		w.closing.Store(true)
		err = w.file.Close()
		<-w.done
	})
	return err
}
