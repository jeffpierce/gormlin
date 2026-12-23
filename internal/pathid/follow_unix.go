//go:build !windows

package pathid

import (
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

func followEntry(dir *os.Root, name string, read bool) (*os.File, error) {
	if read {
		return followAt(dir, name, unix.O_RDONLY)
	}
	return followAt(dir, name, statAtFlags)
}

// listAt opens the folder again beside its os.Root, which would read the
// metadata of every entry.
func listAt(dir *os.Root) ([]fs.DirEntry, bool, error) {
	self, err := followAt(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, false, err
	}
	defer self.Close()
	entries, err := self.ReadDir(-1)
	return entries, false, err
}

func lookAt(path string) (*os.File, error) {
	for {
		fd, err := unix.Open(path, statAtFlags|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
		if err == nil {
			return os.NewFile(uintptr(fd), path), nil
		}
		if err != unix.EINTR {
			return nil, err
		}
	}
}
