//go:build darwin

package pathid

import (
	"bytes"
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func finalPath(f *os.File) (string, error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	// F_GETPATH writes up to MAXPATHLEN bytes. x/sys exposes fcntl with a
	// pointer argument only through FcntlFlock, so the buffer is passed there;
	// it is heap allocated and larger than the struct the signature names.
	buf := new([unix.PathMax]byte)
	var getErr error
	if err := conn.Control(func(fd uintptr) {
		getErr = unix.FcntlFlock(fd, unix.F_GETPATH, (*unix.Flock_t)(unsafe.Pointer(buf)))
	}); err != nil {
		return "", err
	}
	if getErr != nil {
		return "", getErr
	}
	end := bytes.IndexByte(buf[:], 0)
	if end <= 0 {
		return "", errors.New("F_GETPATH returned no path")
	}
	return string(buf[:end]), nil
}
