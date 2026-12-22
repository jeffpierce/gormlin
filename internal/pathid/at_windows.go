//go:build windows

package pathid

import (
	"io/fs"
	"os"
)

func statAt(dir *os.Root, name string) (string, fs.FileInfo, error) {
	end, err := walkFrom(dir, name, localHops)
	if err != nil {
		return "", nil, err
	}
	defer end.dir.Close()
	path, err := end.final()
	if err != nil {
		return "", nil, err
	}
	info, err := end.stat()
	return path, info, err
}

func openAt(dir *os.Root, name string) (*os.File, error) {
	end, err := walkFrom(dir, name, localHops)
	if err != nil {
		return nil, err
	}
	defer end.dir.Close()
	return end.open(name)
}
