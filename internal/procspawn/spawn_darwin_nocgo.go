//go:build darwin && !cgo

package procspawn

import "errors"

// posixSpawn needs cgo. Gormlin's macOS build always enables cgo (CEF); this
// stub only lets cgo-less darwin type checks of callers compile.
func posixSpawn(path string, argv, env []string, dir string, fds []int, setpgid bool, pgid int) (int, error) {
	return 0, errors.New("procspawn: posix_spawn requires cgo")
}
