package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// held counts, for each folder Gormlin made to hold a protected place that was
// not there, the commands that rely on it. Removing such a folder while a
// command runs would uncover the place for that command.
var held = struct {
	sync.Mutex
	users map[string]int
}{users: map[string]int{}}

// holdPlace makes sure something is at path, below root, for as long as a
// command runs: an empty folder where nothing is. A command could otherwise
// put a link or a file there and have a sign-in written to it later. A folder,
// because no program writes a file over it, and git does not see it. The
// returned function removes what this made once no command needs it, unless
// something is in it by then. ours reports that path is such a folder.
func holdPlace(root, path string) (release func(), ours bool, err error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return nil, false, err
	}
	held.Lock()
	defer held.Unlock()
	var mine []string
	dir := root
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, name)
		err := os.Mkdir(dir, 0o700)
		if errors.Is(err, os.ErrExist) && held.users[dir] == 0 {
			continue // the project's own
		}
		if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.ENOTDIR) {
			break // a command cannot make it either
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			letGo(mine)
			return nil, false, err
		}
		held.users[dir]++
		mine = append(mine, dir)
	}
	return sync.OnceFunc(func() {
		held.Lock()
		defer held.Unlock()
		letGo(mine)
	}), held.users[path] > 0, nil
}

// letGo gives up folders, the innermost first. One that holds something by now
// stays.
func letGo(folders []string) {
	for _, dir := range slices.Backward(folders) {
		if held.users[dir]--; held.users[dir] == 0 {
			delete(held.users, dir)
			_ = os.Remove(dir)
		}
	}
}
