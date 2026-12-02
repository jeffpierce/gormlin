//go:build windows

package gitworktree

import (
	"io/fs"
	"syscall"
)

// A reparse directory is not necessarily reported as ModeSymlink or even
// non-directory by Go. Check the original Windows attribute before descending.
func worktreeReparsePoint(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
