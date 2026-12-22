//go:build !windows

package pathid

import (
	"io/fs"
	"syscall"
)

func linkedFile(path string, entry fs.DirEntry) (LinkedFile, error) {
	info, err := entry.Info()
	if err != nil {
		return LinkedFile{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return LinkedFile{}, syscall.ENOTSUP
	}
	return LinkedFile{Path: path, ID: FileID{uint64(stat.Dev), uint64(stat.Ino)}, Names: uint64(stat.Nlink)}, nil
}
