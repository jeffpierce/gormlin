//go:build windows

package pathid

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// resolveExisting opens the entry (following symlinks and junctions alike;
// filepath.EvalSymlinks does not follow junctions) and asks Windows where the
// handle really is. The result is the long, case-correct name.
func resolveExisting(path string) (string, error) {
	handle, err := openToLook(path)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(handle)
	return finalPathOfHandle(handle)
}

func lookAt(path string) (*os.File, error) {
	handle, err := openToLook(path)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func openToLook(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func finalPath(f *os.File) (string, error) {
	return finalPathOfHandle(windows.Handle(f.Fd()))
}

func finalPathOfHandle(handle windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			return filepath.Clean(trimExtended(windows.UTF16ToString(buf[:n]))), nil
		}
		buf = make([]uint16, n+1)
	}
}

// trimExtended turns \\?\C:\x into C:\x and \\?\UNC\host\share into \\host\share.
func trimExtended(path string) string {
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(path, `\\?\`)
}

func isReparsePoint(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
