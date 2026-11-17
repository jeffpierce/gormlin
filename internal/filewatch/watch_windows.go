//go:build windows

package filewatch

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// changeMask is what ReadDirectoryChangesW reports: an entry created,
// removed or renamed (a save by rename), and a file's size or last write
// time (a save in place).
const changeMask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_SIZE |
	windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_CREATION

// Windows file names compare without case.
func foldName(name string) string { return strings.ToLower(name) }

type dirWatch struct {
	path    string
	handle  windows.Handle
	ov      windows.Overlapped
	buf     []uint32 // DWORD-aligned FILE_NOTIFY_INFORMATION records
	names   map[string]bool
	pending bool
}

// maxWaitObjects is WaitForMultipleObjects' handle limit; one is the stop event.
const maxWaitObjects = 64

type windowsWatcher struct {
	*notifier
	stop      windows.Handle // closed by Close, after run has ended
	dirs      []*dirWatch    // owned by run
	closeOnce sync.Once
}

func start(dirs map[string]map[string]bool) (Watcher, error) {
	if len(dirs) > maxWaitObjects-1 {
		return nil, fmt.Errorf("filewatch: %d directories exceed one wait", len(dirs))
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("filewatch: stop event: %w", err)
	}
	w := &windowsWatcher{notifier: newNotifier(), stop: stop}
	for path, names := range dirs {
		d, err := openDir(path, names)
		if err == nil {
			w.dirs = append(w.dirs, d)
			if err = d.arm(); err != nil {
				err = fmt.Errorf("filewatch: watch %s: %w", path, err)
			}
		}
		if err != nil {
			w.release()
			windows.CloseHandle(stop)
			return nil, err
		}
	}
	go w.run()
	return w, nil
}

func openDir(path string, names map[string]bool) (*dirWatch, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("filewatch: open %s: %w", path, err)
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("filewatch: event for %s: %w", path, err)
	}
	d := &dirWatch{path: path, handle: h, buf: make([]uint32, 16<<10), names: names}
	d.ov.HEvent = ev
	return d, nil
}

// arm issues the next asynchronous read of the directory's changes.
func (d *dirWatch) arm() error {
	if err := windows.ResetEvent(d.ov.HEvent); err != nil {
		return err
	}
	err := windows.ReadDirectoryChanges(d.handle, (*byte)(unsafe.Pointer(&d.buf[0])), uint32(len(d.buf)*4),
		false, changeMask, nil, &d.ov, 0)
	if err != nil && err != windows.ERROR_IO_PENDING {
		return err
	}
	d.pending = true
	return nil
}

func (w *windowsWatcher) run() {
	handles := []windows.Handle{w.stop}
	for _, d := range w.dirs {
		handles = append(handles, d.ov.HEvent)
	}
	var failure error
	for failure == nil {
		event, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			failure = fmt.Errorf("filewatch: wait: %w", err)
			break
		}
		i := int(event - windows.WAIT_OBJECT_0)
		if i == 0 {
			break
		}
		if i < 0 || i >= len(handles) {
			failure = fmt.Errorf("filewatch: wait returned %#x", event)
			break
		}
		failure = w.collect(w.dirs[i-1])
	}
	w.release()
	w.finish(failure)
}

// collect reads one completed directory read, raises Changes when it names
// a watched file (or when the records were lost), and arms the next read.
func (w *windowsWatcher) collect(d *dirWatch) error {
	var n uint32
	err := windows.GetOverlappedResult(d.handle, &d.ov, &n, false)
	d.pending = false
	switch {
	case err == windows.ERROR_NOTIFY_ENUM_DIR || (err == nil && n == 0):
		// More changed than the buffer held; which names is unknown.
		w.raise()
	case err != nil:
		return fmt.Errorf("filewatch: read changes in %s: %w", d.path, err)
	case d.matches(n):
		w.raise()
	}
	if err := d.arm(); err != nil {
		return fmt.Errorf("filewatch: watch %s again: %w", d.path, err)
	}
	return nil
}

func (d *dirWatch) matches(n uint32) bool {
	base := unsafe.Pointer(&d.buf[0])
	for offset := uint32(0); offset < n; {
		info := (*windows.FileNotifyInformation)(unsafe.Add(base, offset))
		name := unsafe.Slice(&info.FileName, info.FileNameLength/2)
		if d.names[foldName(string(utf16.Decode(name)))] {
			return true
		}
		if info.NextEntryOffset == 0 {
			break
		}
		offset += info.NextEntryOffset
	}
	return false
}

// release cancels any read still in flight, waits for it to end so the
// buffer is no longer written, and closes the directory handles.
func (w *windowsWatcher) release() {
	for _, d := range w.dirs {
		if d.pending {
			_ = windows.CancelIoEx(d.handle, &d.ov)
			var n uint32
			_ = windows.GetOverlappedResult(d.handle, &d.ov, &n, true)
			d.pending = false
		}
		windows.CloseHandle(d.handle)
		windows.CloseHandle(d.ov.HEvent)
	}
	w.dirs = nil
}

// Close stops the watch, waits for run to release the directories, and
// closes the stop event.
func (w *windowsWatcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		if err = windows.SetEvent(w.stop); err != nil {
			// run still waits on the event, so it stays open.
			return
		}
		<-w.done
		windows.CloseHandle(w.stop)
	})
	return err
}
