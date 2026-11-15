//go:build windows

package palace

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

var errSimilarityTempBusy = errors.New("similarity temp lock is busy")

type similarityTempLock struct {
	file       *os.File
	overlapped windows.Overlapped
}

func similarityTempAcquire(path string, nonblocking bool) (*similarityTempLock, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("similarity temp: lock is not a regular file: %s", path)
	}
	lock := &similarityTempLock{file: file}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if nonblocking {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	if err = windows.LockFileEx(handle, flags, 0, 1, 0, &lock.overlapped); err != nil {
		_ = file.Close()
		if nonblocking && errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errSimilarityTempBusy
		}
		return nil, err
	}
	return lock, nil
}

func (l *similarityTempLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := errors.Join(windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &l.overlapped), l.file.Close())
	l.file = nil
	return err
}
