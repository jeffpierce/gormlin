//go:build !windows

package gitworktree

import "io/fs"

// Ordinary symlinks on these platforms are not Windows reparse points. Git
// and os.RemoveAll unlink them without walking their targets.
func worktreeReparsePoint(fs.FileInfo) bool { return false }
