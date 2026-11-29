package joboutput

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"os"
)

// Accounting, and the read of a finished capture, cannot use display's
// torn-line skipping: retained bytes that cannot be read are an error, not
// output that was never kept. The scanner is bounded.
func (s *Store) readRetainedLog(ctx context.Context, target seam.JobTarget, required bool, visit func([]byte) error) error {
	finish, err := s.beginOutputOwner(ctx, target)
	if err != nil {
		return err
	}
	defer finish()
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return err
	}
	return s.readLogAt(rel, required, visit)
}

func (s *Store) readLogAt(rel string, required bool, visit func([]byte) error) error {
	path, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read retained output %s: %w", rel, err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), filestore.MaxLineBytes+1)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if eof && len(data) > 0 {
			return 0, nil, fmt.Errorf("torn output log line")
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		if err := visit(scanner.Bytes()); err != nil {
			return fmt.Errorf("retained output %s: %w", rel, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("retained output %s: %w", rel, err)
	}
	return nil
}
