//go:build !windows

package gitworktree

func longWorktreePath(path string) string { return path }
