package gitworktree

import "golang.org/x/sys/windows"

// Expand Windows 8.3 names without resolving symlinks or junctions. If the
// filesystem cannot expand the path, keep the original spelling for comparison.
func longWorktreePath(path string) string {
	in, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	if err == nil && n >= uint32(len(buf)) && n <= windows.MAX_LONG_PATH {
		buf = make([]uint16, n)
		n, err = windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	}
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}
