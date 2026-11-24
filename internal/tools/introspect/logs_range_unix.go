//go:build darwin || linux

package introspect

import (
	"os"

	"golang.org/x/sys/unix"
)

func logChangeTime(file *os.File) int64 {
	var info unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &info); err != nil {
		return 0
	}
	return info.Ctim.Nano()
}
