//go:build windows

package pathid

import (
	"io/fs"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procQueryInformationByName = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationByName")

const fileStatInformation = 68

// fileStat is FILE_STAT_INFORMATION.
type fileStat struct {
	id, created, accessed, written, changed, allocated, size int64
	attributes, reparseTag, links, access                    uint32
}

// linkedFile asks for the number of names without opening the file, which is
// cheaper. Some file systems need the file opened.
func linkedFile(path string, _ fs.DirEntry) (LinkedFile, error) {
	name, err := windows.NewNTUnicodeString(ntPath(path))
	if err != nil {
		return LinkedFile{}, err
	}
	object := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	object.Length = uint32(unsafe.Sizeof(object))
	var status windows.IO_STATUS_BLOCK
	var stat fileStat
	if procQueryInformationByName.Find() == nil {
		result, _, _ := procQueryInformationByName.Call(uintptr(unsafe.Pointer(&object)), uintptr(unsafe.Pointer(&status)),
			uintptr(unsafe.Pointer(&stat)), unsafe.Sizeof(stat), fileStatInformation)
		switch windows.NTStatus(result) {
		case windows.STATUS_SUCCESS:
			return LinkedFile{Path: path, Names: uint64(stat.links)}, nil
		case windows.STATUS_DELETE_PENDING:
			return LinkedFile{}, fs.ErrNotExist
		}
	}
	handle, err := OpenForNames(path)
	if err != nil {
		return LinkedFile{}, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return LinkedFile{}, err
	}
	return LinkedFile{Path: path, Names: uint64(info.NumberOfLinks)}, nil
}

// OpenForNames opens a file for its names and permissions only. That works
// also while another program holds the file for itself. Links are not followed.
func OpenForNames(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func ntPath(path string) string {
	if rest, ok := strings.CutPrefix(path, `\\?\`); ok {
		return `\??\` + rest
	}
	if rest, ok := strings.CutPrefix(path, `\\`); ok {
		return `\??\UNC\` + rest
	}
	return `\??\` + path
}
