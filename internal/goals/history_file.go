package goals

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// HistoryExt is the goal history sidecar: jobs/goal/<goal id>.history, beside the goal file. It is one of jobfiles'
// declared sidecars, so archive moves it with the goal, unarchive brings it back and delete removes it. The
// reader below looks in jobs/goal/, then jobs/archive/goal/<YYYY-MM>/, then the flat jobs/archive/goal/ of goals
// archived before month folders existed.
const HistoryExt = jobfiles.HistoryExt

// historyPath is the sidecar's absolute path: the archive folder when only a file there exists, otherwise the
// active folder (also where a new sidecar is created).
func historyPath(files *filestore.Store, id string) (string, error) {
	if files == nil {
		return "", fmt.Errorf("goals: authority unavailable")
	}
	active, err := files.Path(jobfiles.KindFolder(KindGoal) + "/" + id + HistoryExt)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(active); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
		return active, nil
	}
	if archive, err := files.Path(jobfiles.KindArchiveFolder(KindGoal)); err == nil {
		if _, statErr := os.Stat(filepath.Join(archive, id+HistoryExt)); statErr == nil {
			return filepath.Join(archive, id+HistoryExt), nil
		}
		matches, _ := filepath.Glob(filepath.Join(archive, "*", id+HistoryExt)) // a goal id holds no pattern characters
		for _, match := range matches {
			if jobfiles.IsArchiveMonth(filepath.Base(filepath.Dir(match))) {
				return match, nil
			}
		}
	}
	return active, nil
}

// sidecarLine is one complete line read from the sidecar and where it ends.
type sidecarLine struct {
	histLine
	end int64
}

// readSidecar returns every complete line of the sidecar with the offset each ends at, and the file's length.
// A missing sidecar has no lines. Bytes after the last newline are a write that never finished; they are not
// returned as a line, and the length still counts them so the caller can cut them.
func readSidecar(path string) (lines []sidecarLine, size int64, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var offset int64
	for len(data) > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			break
		}
		raw := data[:nl]
		data = data[nl+1:]
		offset += int64(nl) + 1
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var line sidecarLine
		if err := json.Unmarshal(raw, &line.histLine); err != nil {
			return nil, 0, fmt.Errorf("goals: history line ending at byte %d is unreadable: %w", offset, err)
		}
		line.end = offset
		lines = append(lines, line)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	return lines, info.Size(), nil
}

// appendSidecar writes lines at the end of the sidecar, which must be exactly want bytes long: anything past
// that is what an earlier failed save left (its goal file never landed), and is cut first. overwrite replaces
// the whole file instead (the one-time move of a legacy goal's history). It syncs before returning.
func appendSidecar(path string, lines []byte, want int64, overwrite bool) error {
	flags := os.O_CREATE | os.O_WRONLY
	if overwrite {
		flags |= os.O_TRUNC
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("goals: create history folder: %w", err)
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return fmt.Errorf("goals: open history: %w", err)
	}
	defer f.Close()
	if !overwrite {
		info, err := f.Stat()
		if err != nil {
			return fmt.Errorf("goals: stat history: %w", err)
		}
		if info.Size() != want {
			if err = f.Truncate(want); err != nil {
				return fmt.Errorf("goals: cut history to %d bytes: %w", want, err)
			}
		}
	}
	if _, err = f.WriteAt(lines, want); err != nil {
		return fmt.Errorf("goals: append history: %w", err)
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("goals: sync history: %w", err)
	}
	return nil
}

// cutSidecar shortens the sidecar to size bytes.
func cutSidecar(path string, size int64) error {
	if err := os.Truncate(path, size); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// lineOf is one record's JSON as a sidecar line, newline included.
func lineOf(list string, index int, raw []byte) ([]byte, error) {
	line, err := json.Marshal(histLine{List: list, Index: index, Rec: raw})
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// applyLine puts one sidecar line's record into h.
func applyLine(h *goalHistory, line histLine) error {
	l, ok := histListNamed(line.List)
	if !ok {
		return fmt.Errorf("goals: history names an unknown list %q", line.List)
	}
	if err := l.put(h, line.Index, line.Rec); err != nil {
		return fmt.Errorf("goals: history %s: %w", line.List, err)
	}
	return nil
}
