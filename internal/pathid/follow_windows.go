//go:build windows

package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func followEntry(dir *os.Root, name string, read bool) (*os.File, error) {
	path := filepath.Join(dir.Name(), name)
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, &os.PathError{Op: "openat", Path: path, Err: fs.ErrInvalid}
	}
	self, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	access := uint32(windows.FILE_READ_ATTRIBUTES)
	if read {
		access = windows.FILE_GENERIC_READ
	}
	handle, err := openRelative(self, name, access, 0)
	if !read && errors.Is(err, windows.STATUS_IO_REPARSE_TAG_NOT_HANDLED) {
		// Not a link: a socket, or an entry only its own program can open.
		handle, err = openRelative(self, name, access, windows.FILE_OPEN_REPARSE_POINT)
	}
	if status, ok := err.(windows.NTStatus); ok {
		err = status.Errno()
	}
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func openRelative(self *os.File, name string, access, options uint32) (windows.Handle, error) {
	object, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(self.Fd()), ObjectName: object, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE, &attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		options|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_FOR_BACKUP_INTENT, 0, 0)
	return handle, err
}

// listAt has the listing tell which file each entry is, as os.File.ReadDir
// does where the file system can open a file by that (FAT cannot).
func listAt(dir *os.Root) ([]fs.DirEntry, bool, error) {
	self, err := dir.Open(".")
	if err != nil {
		return nil, false, err
	}
	defer self.Close()
	const identifies = windows.FILE_SUPPORTS_OBJECT_IDS | windows.FILE_SUPPORTS_OPEN_BY_FILE_ID
	var flags uint32
	if windows.GetVolumeInformationByHandle(windows.Handle(self.Fd()), nil, 0, nil, nil, &flags, nil, 0) != nil {
		flags = 0
	}
	entries, err := self.ReadDir(-1)
	return entries, flags&identifies == identifies, err
}
