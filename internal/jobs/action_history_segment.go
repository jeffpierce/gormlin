package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const defaultActionHistory = "history.jsonl"

type actionHistoryPointer struct {
	Version int    `json:"version"`
	History string `json:"history"`
}

// actionHistoryName is called under the jobfiles placement lock. Empty legacy
// pointer means the original history. A malformed pointer is never silently
// treated as the original segment.
func actionHistoryName(dir string) (string, error) {
	name, _, err := latestActionPointer(dir)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return defaultActionHistory, nil
	}
	if err != nil {
		return "", err
	}
	var pointer actionHistoryPointer
	if json.Unmarshal(raw, &pointer) != nil || pointer.Version != 1 || !validActionSegment(pointer.History) {
		return "", fmt.Errorf("action history active segment is invalid")
	}
	return pointer.History, nil
}

func validActionSegment(name string) bool {
	if !strings.HasPrefix(name, "history-segment-") || !strings.HasSuffix(name, ".jsonl") || filepath.Base(name) != name {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, "history-segment-"), ".jsonl")
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// switchUnreadableActionHistory leaves the old file in place. A new segment,
// retaining the current exact anchor, is synced before its immutable damage
// manifest and active pointer. A crash before pointer replacement leaves the
// prior segment current; after it, the new segment and uncertainty are durable.
// Caller holds the job owner and jobfiles placement locks.
func (s *Store) switchUnreadableActionHistory(dir string, b body, oldName string, cause error) error {
	name, id, err := s.createActionRecoverySegment(dir, b)
	if err != nil {
		return err
	}
	damage := actionDamage{Version: 2, Target: b.Record.JobTarget, Original: oldName, Digest: id, Anchor: b.ActionAnchor}
	if err = writeActionDamageManifest(filepath.Join(dir, "damage"), damage); err != nil {
		return err
	}
	if err = writeActionHistoryPointer(dir, actionHistoryPointer{Version: 1, History: name}); err != nil {
		return err
	}
	s.actionMutationLog(slog.LevelWarn, "job action history segment replaced", "module", "jobs", "receipt", true, "job_id", b.Record.JobID,
		"prior_segment", oldName, "current_segment", name, "cause", cause.Error(),
		"effect", "prior history retained unread; prior target command identity remains unknown")
	return nil
}

func (s *Store) createActionRecoverySegment(dir string, b body) (string, string, error) {
	if err := os.MkdirAll(filepath.Join(dir, "damage"), 0o700); err != nil {
		return "", "", err
	}
	id := string(seam.NewOpaqueID())
	name := "history-segment-" + id + ".jsonl"
	if !validActionSegment(name) {
		return "", "", fmt.Errorf("new action segment identity is invalid")
	}
	segment, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", err
	}
	if b.ActionAnchor != nil {
		err = writeActionLine(segment, actionJournalRecord{Phase: "prepared", Action: *b.ActionAnchor})
		if err == nil {
			err = writeActionLine(segment, actionJournalRecord{Phase: "committed", Action: *b.ActionAnchor})
		}
		if err == nil {
			previous, found, readErr := readActionIndex(dir, b.Record.JobTarget, b.ActionAnchor.Receipt.CommandID)
			if readErr != nil {
				s.actionMutationLog(slog.LevelWarn, "job action anchored progress unavailable", "module", "jobs", "job_id", b.Record.JobID, "cause", readErr.Error(), "effect", "saved admission retained; progress remains unknown")
			} else if found && previous.Phase == "progress" {
				if !reflect.DeepEqual(previous.Action.Receipt, b.ActionAnchor.Receipt) || !actionTransition(b.ActionAnchor.State, previous.Action.State) {
					err = fmt.Errorf("anchored action progress conflicts with saved receipt")
				} else {
					err = writeActionLine(segment, previous)
				}
			}
		}
	}
	if err == nil {
		err = segment.Sync()
	}
	if closeErr := segment.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", "", fmt.Errorf("prepare independent action segment: %w", err)
	}
	syncActionDir(dir)
	return name, id, nil
}

func writeActionHistoryPointer(dir string, pointer actionHistoryPointer) error {
	_, generation, err := latestActionPointer(dir)
	if err != nil {
		return err
	}
	if generation > 0 {
		return writeActionPointerGeneration(dir, pointer, generation+1)
	}
	tmp, err := os.CreateTemp(dir, ".history-pointer-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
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
	if err = os.Rename(name, filepath.Join(dir, "history-active.json")); err != nil {
		return err
	}
	syncActionDir(dir)
	return nil
}
