//go:build darwin || linux

package palace

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

var errSimilarityTempBusy = errors.New("similarity temp lock is busy")

type similarityTempLock struct{ file *os.File }

func similarityTempAcquire(path string, nonblocking bool) (*similarityTempLock, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("similarity temp: lock is not a regular file: %s", path)
	}
	flags := syscall.LOCK_EX
	if nonblocking {
		flags |= syscall.LOCK_NB
	}
	if err = syscall.Flock(fd, flags); err != nil {
		_ = file.Close()
		if nonblocking && (errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)) {
			return nil, errSimilarityTempBusy
		}
		return nil, err
	}
	return &similarityTempLock{file: file}, nil
}

func (l *similarityTempLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := errors.Join(syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN), l.file.Close())
	l.file = nil
	return err
}
