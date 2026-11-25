package jobfiles

import (
	"os"

	"golang.org/x/sys/windows"
)

// Share deletion, so a read does not refuse a concurrent move (rename) of the file. It does not make a replace
// safe: on Windows a rename that replaces this file is refused while the handle is open, even sharing delete, so
// the replacing writer retries for a bounded time (filestore replaceRetry).
func openExactEnvelope(name string) (*os.File, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(handle), name), nil
}
