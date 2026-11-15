package jobs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A history read captures a byte boundary, then opens only one small chunk at
// a time under the jobfiles placement lock. Slow history reads therefore do
// not hold the job mutex or a Windows file handle across the whole scan.
type actionSnapshot struct {
	store        *Store
	target       seam.JobTarget
	history      string
	size, offset int64
}

func (s *Store) actionSnapshotSize(target seam.JobTarget, required bool) (int64, error) {
	_, size, err := s.actionSnapshotRef(target, required)
	return size, err
}

func (s *Store) actionSnapshotRef(target seam.JobTarget, required bool) (string, int64, error) {
	var size int64
	var name string
	err := s.withActions(target, func(dir string) error {
		var err error
		name, err = actionHistoryName(dir)
		if err != nil {
			return err
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) && !required {
			return nil
		}
		if err != nil {
			return err
		}
		size = info.Size()
		if required && size == 0 {
			return fmt.Errorf("action journal is unexpectedly empty")
		}
		return nil
	})
	return name, size, err
}

func (r *actionSnapshot) Read(buffer []byte) (int, error) {
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if int64(len(buffer)) > r.size-r.offset {
		buffer = buffer[:r.size-r.offset]
	}
	var n int
	err := r.store.withActions(r.target, func(dir string) error {
		name := r.history
		if name == "" {
			var err error
			name, err = actionHistoryName(dir)
			if err != nil {
				return err
			}
		}
		if name != defaultActionHistory && !validActionSegment(name) {
			return fmt.Errorf("action history snapshot identity is invalid")
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		defer f.Close()
		n, err = f.ReadAt(buffer, r.offset)
		if err == io.EOF && n == len(buffer) {
			return nil
		}
		return err
	})
	r.offset += int64(n)
	return n, err
}
