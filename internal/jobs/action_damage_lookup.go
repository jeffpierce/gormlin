package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errRetainedActionConflict = errors.New("retained action identity conflicts across damaged histories")

// findRetainedAction consults preserved segments when a per-command index is
// missing. Unreadable segments are left unknown, never interpreted as proof of
// absence. It reads in bounded chunks without holding the jobs mutex.
func (s *Store) findRetainedAction(ctx context.Context, target seam.JobTarget, command seam.OpaqueID) (actionJournalRecord, bool, error) {
	var damageDir string
	if err := s.withActions(target, func(dir string) error { damageDir = filepath.Join(dir, "damage"); return nil }); err != nil {
		return actionJournalRecord{}, false, err
	}
	directory, err := os.Open(damageDir)
	if errors.Is(err, os.ErrNotExist) {
		return actionJournalRecord{}, false, nil
	}
	if err != nil {
		return actionJournalRecord{}, false, nil
	}
	defer directory.Close()
	var result actionJournalRecord
	found := false
	merge := func(row actionJournalRecord) error {
		if row.Action.Receipt.CommandID != command {
			return nil
		}
		if found && !reflect.DeepEqual(result.Action.Receipt, row.Action.Receipt) {
			return errRetainedActionConflict
		}
		if !found || actionTransition(result.Action.State, row.Action.State) {
			result = row
		}
		found = true
		return nil
	}
	for {
		entries, readErr := directory.ReadDir(32)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return actionJournalRecord{}, false, err
			}
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			damage, ok := s.readDamageManifest(target, entry.Name())
			if !ok {
				continue
			}
			if damage.Anchor != nil && damage.Anchor.Receipt.JobTarget == target && damage.Anchor.Receipt.CommandID == command {
				if err := merge(actionJournalRecord{Phase: "committed", Action: *damage.Anchor}); err != nil {
					return actionJournalRecord{}, false, err
				}
			}
			reader, err := s.retainedDamageSnapshot(target, damage)
			if err != nil {
				continue
			}
			var pending *actionJournalRecord
			err = scanActionReader(reader, target, func(_ int64, row actionJournalRecord) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if row.Action.Receipt.CommandID != command {
					return nil
				}
				switch row.Phase {
				case "prepared":
					copy := row
					pending = &copy
				case "committed":
					if pending == nil || !reflect.DeepEqual(pending.Action, row.Action) {
						return fmt.Errorf("retained action settlement has no matching preparation")
					}
					pending = nil
					return merge(row)
				case "aborted":
					pending = nil
				case "progress":
					if found && reflect.DeepEqual(result.Action.Receipt, row.Action.Receipt) {
						return merge(row)
					}
				}
				return nil
			})
			if ctx.Err() != nil {
				return actionJournalRecord{}, false, ctx.Err()
			}
			if errors.Is(err, errRetainedActionConflict) {
				return actionJournalRecord{}, false, err
			}
			if err != nil {
				s.actionScopedLog(ctx, slog.LevelWarn, "retained action history unreadable", "module", "jobs", "job_id", target.JobID, "cause", err.Error(), "effect", "prior target identity remains unknown")
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return result, found, nil
		}
	}
	if found {
		switch result.Action.ReplayIdentityObservation {
		case seam.JobReplayPriorConflict, seam.JobReplayPriorTargetAndGlobalUnknown:
		case seam.JobReplayPriorGlobalUnknown:
			result.Action.ReplayIdentityObservation = seam.JobReplayPriorTargetAndGlobalUnknown
		default:
			result.Action.ReplayIdentityObservation = seam.JobReplayPriorTargetUnknown
		}
	}
	return result, found, nil
}

func (s *Store) readDamageManifest(target seam.JobTarget, name string) (actionDamage, bool) {
	var damage actionDamage
	err := s.withActions(target, func(dir string) error {
		f, err := os.Open(filepath.Join(dir, "damage", name))
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, filestore.MaxLineBytes+1))
		if err != nil || len(raw) > filestore.MaxLineBytes {
			return fmt.Errorf("damage manifest unavailable")
		}
		return json.Unmarshal(raw, &damage)
	})
	if err != nil || damage.Target != target || damage.Digest == "" {
		return actionDamage{}, false
	}
	if damage.Version == 1 && damage.Original == "history-"+damage.Digest+".jsonl" && filepath.Base(damage.Original) == damage.Original && damage.PrefixBytes >= 0 {
		return damage, true
	}
	if damage.Version == 2 && (damage.Original == defaultActionHistory || validActionSegment(damage.Original)) {
		return damage, true
	}
	if damage.Version == 3 && damage.Original == "" && validActionSegment("history-segment-"+damage.Digest+".jsonl") && validActionPointerName(damage.Pointer) {
		return damage, true
	}
	return actionDamage{}, false
}

type retainedDamageReader struct {
	store        *Store
	target       seam.JobTarget
	relative     string
	size, offset int64
}

func (s *Store) retainedDamageSnapshot(target seam.JobTarget, damage actionDamage) (*retainedDamageReader, error) {
	if damage.Version == 3 {
		return nil, fmt.Errorf("action history predecessor is unknown")
	}
	relative := damage.Original
	if damage.Version == 1 {
		relative = filepath.Join("damage", damage.Original)
	}
	var size int64
	err := s.withActions(target, func(dir string) error {
		f, err := os.Open(filepath.Join(dir, relative))
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		size = info.Size()
		if damage.Version == 1 {
			if damage.PrefixBytes > size {
				return fmt.Errorf("damaged action prefix is unavailable")
			}
			size = damage.PrefixBytes
			return nil
		}
		if size == 0 {
			return nil
		}
		var end [1]byte
		if _, err = f.ReadAt(end[:], size-1); err != nil {
			return err
		}
		if end[0] != '\n' {
			size, err = actionLineStart(f, size)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &retainedDamageReader{store: s, target: target, relative: relative, size: size}, nil
}

func (r *retainedDamageReader) Read(buffer []byte) (int, error) {
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if int64(len(buffer)) > r.size-r.offset {
		buffer = buffer[:r.size-r.offset]
	}
	var n int
	err := r.store.withActions(r.target, func(dir string) error {
		f, err := os.Open(filepath.Join(dir, r.relative))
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
