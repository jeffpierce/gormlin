package conversation

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func transcriptSidecarFileID(file *os.File, _ os.FileInfo) (id, change string, err error) {
	handle := windows.Handle(file.Fd())
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil {
		return
	}
	// FILE_BASIC_INFO includes ChangeTime, which also detects same-size edits
	// with a restored last-write time.
	var basic struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	if err = windows.GetFileInformationByHandleEx(handle, 0, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return
	}
	return fmt.Sprintf("%x:%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, basic.Created),
		fmt.Sprintf("%d:%d", basic.Written, basic.Changed), nil
}

func replaceTranscriptSidecar(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func syncSidecarDirectory(string) error { return nil }
