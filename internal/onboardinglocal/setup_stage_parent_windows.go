//go:build windows

package onboardinglocal

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Pin every path component without delete sharing, and refuse reparse
// traversal. The installer still receives a path, so its ancestors must not
// be replaceable while the owned stage is live.
func pinSetupStageParents(path string) ([]windows.Handle, error) {
	path = filepath.Clean(path)
	volume := filepath.VolumeName(path)
	if volume == "" || strings.HasPrefix(volume, `\\`) || !filepath.IsAbs(path) {
		return nil, errSetupStageParentUnsupported
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(root, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	handles := []windows.Handle{h}
	components := strings.TrimPrefix(path[len(volume):], `\`)
	if components == "" {
		return handles, nil
	}
	for _, part := range strings.Split(components, `\`) {
		if part == "" || part == "." || part == ".." {
			closeSetupStageParents(handles)
			return nil, errSetupStageParentUnsupported
		}
		name, err := windows.NewNTUnicodeString(part)
		if err != nil {
			closeSetupStageParents(handles)
			return nil, err
		}
		oa := windows.OBJECT_ATTRIBUTES{RootDirectory: h, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
		oa.Length = uint32(unsafe.Sizeof(oa))
		var next windows.Handle
		var status windows.IO_STATUS_BLOCK
		err = windows.NtCreateFile(&next, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
			&oa, &status, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN,
			windows.FILE_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
		if err != nil {
			closeSetupStageParents(handles)
			return nil, err
		}
		handles = append(handles, next)
		var info windows.ByHandleFileInformation
		if err = windows.GetFileInformationByHandle(next, &info); err != nil {
			closeSetupStageParents(handles)
			return nil, err
		}
		if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			closeSetupStageParents(handles)
			return nil, errSetupStageParentUnsupported
		}
		h = next
	}
	return handles, nil
}

func closeSetupStageParents(handles []windows.Handle) {
	for i := len(handles) - 1; i >= 0; i-- {
		_ = windows.CloseHandle(handles[i])
	}
}
