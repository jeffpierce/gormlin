package sandbox

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// otherFilesystems reports places on a file system no granted folder has a
// part of. A hard link cannot leave its file system, so their files have no
// name a command could read. It keeps the search out of the desktop's network
// folders below /run/user.
func (c *linkCheck) otherFilesystems() func(string) bool {
	device := func(path string) (uint64, bool) {
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			info, err = os.Stat(filepath.Dir(path))
		}
		if err != nil {
			return 0, false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		return stat.Dev, ok
	}
	granted := append(c.own[:len(c.own):len(c.own)], c.Programs...)
	devices := map[uint64]bool{}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	for line := range strings.Lines(string(mounts)) {
		if fields := strings.Fields(line); len(fields) > 4 {
			if path := unescapeMount(fields[4]); underAny(granted, path) {
				if id, ok := device(path); ok {
					devices[id] = true
				}
			}
		}
	}
	for _, folder := range granted {
		if id, ok := device(folder); ok {
			devices[id] = true
		}
	}
	return func(path string) bool {
		id, ok := device(path)
		return err == nil && ok && !devices[id] && !underAny(granted, path)
	}
}

// unescapeMount undoes the octal form of blanks in mountinfo.
func unescapeMount(path string) string {
	var out strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' && i+3 < len(path) {
			if code, err := strconv.ParseUint(path[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(code))
				i += 3
				continue
			}
		}
		out.WriteByte(path[i])
	}
	return out.String()
}
