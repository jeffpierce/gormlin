//go:build linux || darwin

package jobfiles

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func dagSummaryHotFiles(dir string) (map[string][6]uint64, error) {
	files := make(map[string][6]uint64)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !isDAGSummaryEnvelopeName(name) {
			continue
		}
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(dir, name), &st); err != nil {
			return nil, err
		}
		if st.Ino == 0 || st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return nil, fmt.Errorf("active envelope %q has no reliable file identity", name)
		}
		files[name] = [6]uint64{uint64(st.Dev), st.Ino, uint64(st.Mtim.Nano()), uint64(st.Ctim.Nano()), uint64(st.Size), uint64(st.Mode)}
	}
	return files, nil
}
