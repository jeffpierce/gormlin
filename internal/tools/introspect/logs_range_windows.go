package introspect

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func logChangeTime(file *os.File) int64 {
	// FILE_BASIC_INFO includes ChangeTime, which File.Stat does not expose.
	var info struct {
		creationTime, lastAccessTime, lastWriteTime, changeTime int64
		attributes, padding                                     uint32
	}
	if err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0
	}
	return info.changeTime
}
