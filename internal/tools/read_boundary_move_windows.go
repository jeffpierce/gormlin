package tools

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// rename moves the entry name to the folder to through the entry's own open
// handle: the file that was checked is the file that moves, whatever its name
// or its folder's name leads to by then. A link moves as itself.
func (d *DirHandle) rename(name, raw string, verdict ReadVerdict, to *DirHandle, toName string, overwrite bool, only os.FileInfo) (ReadVerdict, error) {
	from, err := d.root.Open(".")
	if err != nil {
		return verdict, err
	}
	defer from.Close()
	into, err := to.root.Open(".")
	if err != nil {
		return verdict, err
	}
	defer into.Close()
	file, err := openToRename(from, name, verdict.Path)
	if err != nil {
		return verdict, err
	}
	defer file.Close()
	if opened, ok := d.boundary.confirmOpen(file, raw, verdict); !ok {
		return opened, nil
	}
	checked, err := file.Stat()
	if err != nil {
		return verdict, err
	}
	if only != nil && !os.SameFile(only, checked) {
		return replacedVerdict(raw, verdict.Path, notTheGivenFile), nil
	}
	if refused, carries := d.boundary.refuseCarrying(checked, raw, verdict.Path, false); carries {
		return refused, nil
	}
	var placed []placedCredential
	if !checked.Mode().IsRegular() {
		placed = d.boundary.placedCredentials()
	}
	if err := renameOpen(file, into, toName, overwrite); err != nil {
		return verdict, &os.LinkError{Op: "rename", Old: raw, New: filepath.Join(to.verdict.Path, toName), Err: err}
	}
	if class := displaced(placed); class != "" {
		place := "it was put back"
		if err := renameOpen(file, from, name, false); err != nil {
			place = fmt.Sprintf("it could not be put back (%v) and is at %q", err, filepath.Join(to.verdict.Path, toName))
		}
		return carriedVerdict(raw, verdict.Path, class, "a credential location ("+class+") left its place with the entry; "+place), nil
	}
	return verdict, nil
}

// openToRename opens the entry itself, through its folder's handle, never what
// it links to. Writing through matches what MoveFileEx is asked for elsewhere.
func openToRename(folder *os.File, name, path string) (*os.File, error) {
	object, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := &windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(folder.Fd()), ObjectName: object, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_WRITE_THROUGH, 0, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: systemError(err)}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// fileRenameInformationEx is FILE_INFORMATION_CLASS FileRenameInformationEx.
const fileRenameInformationEx = 65

// renameOpen is FILE_RENAME_INFORMATION: Flags (0), RootDirectory (8),
// FileNameLength in bytes (16) and FileName (20). The structure is 24 bytes at
// least, also for a name of one character.
func renameOpen(file, into *os.File, name string, overwrite bool) error {
	units, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	units = units[:len(units)-1]
	size := max(24, 20+2*len(units))
	words := make([]uint64, (size+7)/8)
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), 8*len(words))
	binary.LittleEndian.PutUint64(buffer[8:], uint64(into.Fd()))
	binary.LittleEndian.PutUint32(buffer[16:], uint32(2*len(units)))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(buffer[20+2*i:], unit)
	}
	set := func(flags, class uint32) error {
		binary.LittleEndian.PutUint32(buffer, flags)
		var status windows.IO_STATUS_BLOCK
		return windows.NtSetInformationFile(windows.Handle(file.Fd()), &status, &buffer[0], uint32(size), class)
	}
	if !overwrite {
		return systemError(set(0, windows.FileRenameInformation))
	}
	// Replacing a file someone reads needs POSIX semantics, which not every
	// file system has.
	err = set(windows.FILE_RENAME_REPLACE_IF_EXISTS|windows.FILE_RENAME_POSIX_SEMANTICS, fileRenameInformationEx)
	for _, unsupported := range []error{windows.STATUS_INVALID_PARAMETER, windows.STATUS_NOT_SUPPORTED, windows.STATUS_INVALID_INFO_CLASS, windows.STATUS_NOT_IMPLEMENTED} {
		if errors.Is(err, unsupported) {
			err = set(windows.FILE_RENAME_REPLACE_IF_EXISTS, windows.FileRenameInformation)
			break
		}
	}
	return systemError(err)
}

// systemError is a native status as the system error callers compare with.
func systemError(err error) error {
	var status windows.NTStatus
	if errors.As(err, &status) {
		return status.Errno()
	}
	return err
}
