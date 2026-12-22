//go:build windows

package pathid

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileHardLinkInformation is FILE_INFORMATION_CLASS FileHardLinkInformation:
// every name of the open file, each as its folder's file id and its last part.
const fileHardLinkInformation = 46

// maxLinkNames is NTFS's own limit on the names of one file.
const maxLinkNames = 1024

var procOpenFileByID = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileById")

// LinkPaths is every path of the file f is open on when it has more than one
// name (hard links), and nil when it has one. Windows keeps the list with the
// file, and it is read through the handle: no path is looked up by name, so a
// name swapped meanwhile cannot answer for another file. A list that is not
// complete is an error.
func LinkPaths(f *os.File) ([]string, error) {
	handle := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return nil, err
	}
	if info.NumberOfLinks <= 1 {
		return nil, nil
	}
	if info.NumberOfLinks > maxLinkNames {
		return nil, fmt.Errorf("the file has %d names, over the limit of %d", info.NumberOfLinks, maxLinkNames)
	}
	buf := alignedBytes(16 << 10)
	for {
		var status windows.IO_STATUS_BLOCK
		err := windows.NtQueryInformationFile(handle, &status, &buf[0], uint32(len(buf)), fileHardLinkInformation)
		if err == nil {
			break
		}
		// Room for every name at its longest is under 1 MiB.
		if len(buf) >= 1<<20 || !errors.Is(err, windows.STATUS_BUFFER_OVERFLOW) && !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			return nil, fmt.Errorf("list the file's names: %w", err)
		}
		buf = alignedBytes(len(buf) * 4)
	}
	// FILE_LINKS_INFORMATION: BytesNeeded, EntriesReturned, then entries of
	// NextEntryOffset (0), ParentFileId (8), FileNameLength in characters (16)
	// and FileName (20).
	count := binary.LittleEndian.Uint32(buf[4:])
	paths := make([]string, 0, count)
	for at := 8; ; {
		parent := binary.LittleEndian.Uint64(buf[at+8:])
		name := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[at+20])), binary.LittleEndian.Uint32(buf[at+16:]))
		folder, err := pathOfID(handle, parent)
		if err != nil {
			return nil, fmt.Errorf("name a folder that holds the file: %w", err)
		}
		paths = append(paths, filepath.Join(folder, windows.UTF16ToString(name)))
		next := binary.LittleEndian.Uint32(buf[at:])
		if next == 0 {
			break
		}
		at += int(next)
	}
	if len(paths) < int(info.NumberOfLinks) {
		return nil, fmt.Errorf("only %d of the file's %d names were listed", len(paths), info.NumberOfLinks)
	}
	return paths, nil
}

// alignedBytes is a buffer on the 8-byte boundary the native call needs.
func alignedBytes(size int) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&make([]uint64, size/8)[0])), size)
}

// pathOfID is the path of the folder with this file id on the volume of the
// open file.
func pathOfID(onVolume windows.Handle, id uint64) (string, error) {
	descriptor := struct {
		size, kind uint32
		id         [2]uint64
	}{size: 24, id: [2]uint64{id}}
	raw, _, err := procOpenFileByID.Call(uintptr(onVolume), uintptr(unsafe.Pointer(&descriptor)), windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0, windows.FILE_FLAG_BACKUP_SEMANTICS)
	folder := windows.Handle(raw)
	if folder == windows.InvalidHandle {
		return "", err
	}
	defer windows.CloseHandle(folder)
	return finalPathOfHandle(folder)
}
