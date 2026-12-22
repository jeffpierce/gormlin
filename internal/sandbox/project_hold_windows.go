//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sys/windows"
)

// HoldFolders keeps each folder at its path until the returned function is
// called: Windows refuses to rename or remove a folder that is open without
// delete sharing. Files in it can be made, changed, moved and removed.
func HoldFolders(paths []string) (func(), error) {
	var handles []windows.Handle
	letGo := sync.OnceFunc(func() {
		for _, handle := range handles {
			windows.CloseHandle(handle)
		}
	})
	for _, path := range paths {
		name, err := windows.UTF16PtrFromString(path)
		if err == nil {
			var handle windows.Handle
			// Windows checks sharing only for an open that reads or writes.
			handle, err = windows.CreateFile(name, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
				windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err == nil {
				handles = append(handles, handle)
				continue
			}
			if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
				continue
			}
		}
		letGo()
		return nil, fmt.Errorf("keep the folder %q in its place while commands run (it holds a protected location): %w", path, err)
	}
	return letGo, nil
}
