package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const originalActionPointer = "history-active.json"
const actionPointerPrefix = "history-pointer-"

func validActionPointerName(name string) bool {
	if name == originalActionPointer {
		return true
	}
	_, ok := actionPointerGeneration(name)
	return ok
}

func actionPointerGeneration(name string) (uint64, bool) {
	if !strings.HasPrefix(name, actionPointerPrefix) || !strings.HasSuffix(name, ".json") || filepath.Base(name) != name {
		return 0, false
	}
	value := strings.TrimSuffix(strings.TrimPrefix(name, actionPointerPrefix), ".json")
	if len(value) != 16 || strings.ToLower(value) != value {
		return 0, false
	}
	generation, err := strconv.ParseUint(value, 16, 64)
	return generation, err == nil && generation > 0
}

// latestActionPointer examines bounded directory batches. Temporary files and
// incomplete unpublished segments are never pointer generations. A malformed
// highest published pointer is returned to the caller as an error, not skipped.
func latestActionPointer(dir string) (string, uint64, error) {
	folder, err := os.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return originalActionPointer, 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	defer folder.Close()
	name, highest := originalActionPointer, uint64(0)
	for {
		entries, readErr := folder.ReadDir(64)
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if generation, ok := actionPointerGeneration(entry.Name()); ok && generation > highest {
				name, highest = entry.Name(), generation
			}
		}
		if errors.Is(readErr, io.EOF) {
			return name, highest, nil
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
}

// Pointer generations are immutable: prepare and sync a temp file first, then
// publish its unique generation. An interrupted temp is ignored on reopen.
func writeActionPointerGeneration(dir string, pointer actionHistoryPointer, generation uint64) error {
	if generation == 0 {
		return fmt.Errorf("action pointer generation overflow")
	}
	name := fmt.Sprintf("%s%016x.json", actionPointerPrefix, generation)
	if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
		return fmt.Errorf("action pointer generation already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".history-pointer-*.tmp")
	if err != nil {
		return err
	}
	tempName := tmp.Name()
	defer os.Remove(tempName)
	raw, err := json.Marshal(pointer)
	if err == nil {
		_, err = tmp.Write(append(raw, '\n'))
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tempName, filepath.Join(dir, name)); err != nil {
		return err
	}
	syncActionDir(dir)
	return nil
}

// A corrupt or inaccessible pointer cannot prove which already prepared
// segment became active. Leave all prior bytes in place and publish a fresh,
// anchored segment with an explicit unknown-predecessor manifest.
func (s *Store) recoverActionPointer(dir string, b body, cause error) error {
	prior, generation, err := latestActionPointer(dir)
	if err != nil {
		return fmt.Errorf("enumerate action pointers: %w", err)
	}
	if generation == ^uint64(0) {
		return fmt.Errorf("action pointer generation overflow")
	}
	segment, id, err := s.createActionRecoverySegment(dir, b)
	if err != nil {
		return err
	}
	damage := actionDamage{Version: 3, Target: b.Record.JobTarget, Digest: id, Anchor: b.ActionAnchor, Pointer: prior}
	if err = writeActionDamageManifest(filepath.Join(dir, "damage"), damage); err != nil {
		return err
	}
	if err = writeActionPointerGeneration(dir, actionHistoryPointer{Version: 1, History: segment}, generation+1); err != nil {
		return err
	}
	s.actionMutationLog(slog.LevelWarn, "job action pointer recovery published", "module", "jobs", "receipt", true,
		"job_id", b.Record.JobID, "prior_pointer", prior, "current_segment", segment, "cause", cause.Error(),
		"effect", "prior pointer and histories retained; prior target action identity remains unknown")
	return nil
}
