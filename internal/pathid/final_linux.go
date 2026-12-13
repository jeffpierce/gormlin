//go:build linux

package pathid

import (
	"os"
	"strconv"
)

func finalPath(f *os.File) (string, error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var path string
	var readErr error
	if err := conn.Control(func(fd uintptr) {
		path, readErr = os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(fd), 10))
	}); err != nil {
		return "", err
	}
	return path, readErr
}
