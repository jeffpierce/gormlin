//go:build windows

package managedhome

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func emptyCoordinationLock(lock io.Closer) error {
	f, ok := lock.(*os.File)
	if !ok {
		return resourceFailure("manifest_missing_lock_unsafe")
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return resourceCause("manifest_missing_lock_unsafe", err)
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.FileSizeHigh != 0 || info.FileSizeLow != 0 || info.NumberOfLinks != 1 {
		return resourceFailure("manifest_missing_lock_unsafe")
	}
	return nil
}
