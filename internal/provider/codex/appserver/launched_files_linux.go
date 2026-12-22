package appserver

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// LaunchedFiles is what this app-server runs from, as the kernel reports it:
// the Codex binary first, then any library it has loaded. Links and wrapper
// scripts are already resolved there, so nothing is worked out from names.
func (c *Conn) LaunchedFiles() ([]string, error) {
	pid := c.PID()
	if pid <= 0 {
		return nil, fmt.Errorf("the Codex process is not attached")
	}
	binary, err := os.Readlink(processPath(pid, "exe"))
	if err != nil {
		return nil, err
	}
	if len(c.opts.CommandPrefix) > 0 {
		// npm's script becomes Codex where Node can do that; an older Node
		// stays and runs Codex as its only child.
		interpreter, err := filepath.EvalSymlinks(c.opts.CommandBinary)
		if err != nil {
			return nil, err
		}
		if binary == interpreter {
			if pid, err = onlyChild(pid); err != nil {
				return nil, err
			}
			if binary, err = os.Readlink(processPath(pid, "exe")); err != nil {
				return nil, err
			}
		}
	}
	maps, err := os.ReadFile(processPath(pid, "maps"))
	if err != nil {
		return nil, err
	}
	files := []string{binary}
	for line := range strings.Lines(string(maps)) {
		// address perms offset dev inode path; the path may hold spaces.
		fields := strings.Fields(line)
		at := strings.IndexByte(line, '/')
		if len(fields) < 6 || at < 0 || !strings.Contains(fields[1], "x") {
			continue
		}
		path := strings.TrimSuffix(line[at:], "\n")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && !slices.Contains(files, path) {
			files = append(files, path)
		}
	}
	return files, nil
}

func onlyChild(pid int) (int, error) {
	lists, err := filepath.Glob(processPath(pid, "task/*/children"))
	if err != nil {
		return 0, err
	}
	var children []string
	for _, list := range lists {
		data, err := os.ReadFile(list)
		if err != nil {
			return 0, err
		}
		children = append(children, strings.Fields(string(data))...)
	}
	if len(children) != 1 {
		return 0, fmt.Errorf("the script that starts Codex runs %d programs, want 1", len(children))
	}
	return strconv.Atoi(children[0])
}

func processPath(pid int, name string) string { return fmt.Sprintf("/proc/%d/%s", pid, name) }
