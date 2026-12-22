//go:build !windows

package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The kernel follows the link from the open folder. os.Root does not follow
// one that leaves its folder, so the entry is opened with openat.

func statAt(dir *os.Root, name string) (string, fs.FileInfo, error) {
	file, err := followAt(dir, name, statAtFlags)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	path, err := finalPath(file)
	if err != nil {
		return "", nil, err
	}
	info, err := file.Stat()
	return path, info, err
}

func openAt(dir *os.Root, name string) (*os.File, error) { return followAt(dir, name, unix.O_RDONLY) }

// followAt does not wait for the other end of a pipe a link leads to.
func followAt(dir *os.Root, name string, flags int) (*os.File, error) {
	path := filepath.Join(dir.Name(), name)
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, &os.PathError{Op: "openat", Path: path, Err: fs.ErrInvalid}
	}
	self, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	for {
		fd, err := unix.Openat(int(self.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "openat", Path: path, Err: err}
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}
