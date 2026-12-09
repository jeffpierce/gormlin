package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openLPACACL(path string, access uint32) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(ptr, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// Revoking the non-propagated ancestor ACE does not remove the copies new
// children inherited. Walk those branches and remove only this run's SID.
// A local DACL update avoids propagating a concurrent run's ancestor grants.
func (g lpacGrant) removeNewInheritedACEs(sid *windows.SID) error {
	buffer := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(g.handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return err
	}
	if n >= uint32(len(buffer)) {
		return windows.ERROR_INSUFFICIENT_BUFFER
	}
	return stripLPACChildren(windows.UTF16ToString(buffer[:n]), sid)
}

func stripLPACChildren(path string, sid *windows.SID) error {
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		child := filepath.Join(path, entry.Name())
		found, err := stripLPACChild(child, sid)
		cleanupErr = errors.Join(cleanupErr, err)
		if found && entry.IsDir() {
			cleanupErr = errors.Join(cleanupErr, stripLPACChildren(child, sid))
		}
	}
	return cleanupErr
}

func stripLPACChild(path string, sid *windows.SID) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !strings.Contains(sd.String(), sid.String()) {
		return false, err
	}
	h, err := openLPACACL(path, windows.READ_CONTROL|windows.WRITE_DAC)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	found, err := (lpacGrant{handle: h, local: true}).removeACE(sid)
	return found, errors.Join(err, windows.CloseHandle(h))
}
