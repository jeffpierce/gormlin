package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// actionDamage is an immutable record of uncertainty. Original is a complete,
// synced byte-for-byte copy of the pre-recovery journal, including its tail.
// The old anchor is retained before any later control can replace it.
type actionDamage struct {
	Version     int             `json:"version"`
	Target      seam.JobTarget  `json:"target"`
	Original    string          `json:"original"`
	Digest      string          `json:"sha256"`
	PrefixBytes int64           `json:"prefix_bytes"`
	Anchor      *seam.JobAction `json:"anchor,omitempty"`
	Pointer     string          `json:"pointer,omitempty"`
}

// preserveUnknownActionTail records damage before replacing history with its
// validated prefix. Until the atomic replacement, the original stays current;
// after it, the synced copy and manifest remain alongside the new history and
// move/delete with the job sidecar. Prefix byte positions do not change.
func (s *Store) preserveUnknownActionTail(dir, history string, b body, prefixBytes int64, cause error) error {
	path := filepath.Join(dir, history)
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	var anchorSeen bool
	var pending *actionJournalRecord
	var last actionJournalRecord
	err = scanActionReader(io.NewSectionReader(source, 0, prefixBytes), b.Record.JobTarget, func(_ int64, row actionJournalRecord) error {
		last = row
		switch row.Phase {
		case "prepared":
			if pending != nil {
				return fmt.Errorf("overlapping action preparations")
			}
			copy := row
			pending = &copy
		case "committed", "aborted":
			if pending == nil || !reflect.DeepEqual(pending.Action, row.Action) {
				return fmt.Errorf("unmatched action settlement")
			}
			if row.Phase == "committed" && b.ActionAnchor != nil && reflect.DeepEqual(row.Action, *b.ActionAnchor) {
				anchorSeen = true
			}
			pending = nil
		case "progress":
			if pending != nil {
				return fmt.Errorf("action progress precedes settlement")
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("action journal valid prefix is unreadable: %w", err)
	}
	if pending != nil && b.ActionAnchor != nil && reflect.DeepEqual(pending.Action, *b.ActionAnchor) {
		anchorSeen = true
	}
	damageDir := filepath.Join(dir, "damage")
	if err = os.MkdirAll(damageDir, 0o700); err != nil {
		return err
	}
	copyFile, err := os.CreateTemp(damageDir, ".history-*.tmp")
	if err != nil {
		return err
	}
	copyName := copyFile.Name()
	defer os.Remove(copyName)
	hash := sha256.New()
	if _, err = source.Seek(0, io.SeekStart); err == nil {
		_, err = io.Copy(io.MultiWriter(copyFile, hash), source)
	}
	if err == nil {
		err = copyFile.Sync()
	}
	if closeErr := copyFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("preserve damaged action journal: %w", err)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	original := "history-" + digest + ".jsonl"
	copyPath := filepath.Join(damageDir, original)
	if existing, e := os.Open(copyPath); e == nil {
		existingHash := sha256.New()
		_, e = io.Copy(existingHash, existing)
		_ = existing.Close()
		if e != nil || hex.EncodeToString(existingHash.Sum(nil)) != digest {
			return fmt.Errorf("existing damaged action copy differs")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	} else if err = os.Rename(copyName, copyPath); err != nil {
		return err
	}
	syncActionDir(damageDir)
	metadata := actionDamage{Version: 1, Target: b.Record.JobTarget, Original: original, Digest: digest, PrefixBytes: prefixBytes, Anchor: b.ActionAnchor}
	if err = writeActionDamageManifest(damageDir, metadata); err != nil {
		return err
	}
	// Prepare replacement while original remains intact. An anchored receipt
	// missing from the valid prefix is reconstructed only from the exact saved
	// job body, with the original damaged bytes retained for inspection.
	replacement, err := os.CreateTemp(dir, ".history-recovered-*.tmp")
	if err != nil {
		return err
	}
	replacementName := replacement.Name()
	defer os.Remove(replacementName)
	if _, err = source.Seek(0, io.SeekStart); err == nil {
		_, err = io.CopyN(replacement, source, prefixBytes)
	}
	if err == nil && b.ActionAnchor != nil && !anchorSeen {
		if last.Phase == "prepared" {
			err = writeActionLine(replacement, actionJournalRecord{Phase: "aborted", Action: last.Action})
		}
		if err == nil {
			err = writeActionLine(replacement, actionJournalRecord{Phase: "prepared", Action: *b.ActionAnchor})
		}
		if err == nil {
			err = writeActionLine(replacement, actionJournalRecord{Phase: "committed", Action: *b.ActionAnchor})
		}
		if err == nil {
			previous, found, readErr := readActionIndex(dir, b.Record.JobTarget, b.ActionAnchor.Receipt.CommandID)
			if readErr != nil {
				err = fmt.Errorf("preserve anchored action progress: %w", readErr)
			} else if found && previous.Phase == "progress" {
				if !reflect.DeepEqual(previous.Action.Receipt, b.ActionAnchor.Receipt) || !actionTransition(b.ActionAnchor.State, previous.Action.State) {
					err = fmt.Errorf("anchored action progress conflicts with saved receipt")
				} else {
					err = writeActionLine(replacement, previous)
				}
			}
		}
	}
	if err == nil {
		err = replacement.Sync()
	}
	if closeErr := replacement.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("prepare recovered action history: %w", err)
	}
	if err = source.Close(); err != nil {
		return err
	}
	if err = os.Rename(replacementName, path); err != nil {
		return fmt.Errorf("publish recovered action history: %w", err)
	}
	syncActionDir(dir)
	s.actionMutationLog(slog.LevelWarn, "job action journal damage retained", "module", "jobs", "receipt", true, "job_id", b.Record.JobID,
		"damage_sha256", digest, "valid_prefix_bytes", prefixBytes, "cause", cause.Error(),
		"effect", "original history retained; prior target command identity remains unknown")
	return nil
}

func writeActionLine(w io.Writer, row actionJournalRecord) error {
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

func writeActionDamageManifest(dir string, damage actionDamage) error {
	path := filepath.Join(dir, "history-"+damage.Digest+".json")
	if raw, err := os.ReadFile(path); err == nil {
		var prior actionDamage
		if json.Unmarshal(raw, &prior) != nil || !reflect.DeepEqual(prior, damage) {
			return fmt.Errorf("action damage manifest differs")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".damage-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	raw, err := json.Marshal(damage)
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
	if err = os.Rename(name, path); err != nil {
		return err
	}
	syncActionDir(dir)
	return nil
}

func syncActionDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}

// actionTargetIdentityUncertain is called with s.mu held. An unreadable
// manifest means unknown identity, not proof of complete history and not a
// reason to prevent a fresh operator control.
func (s *Store) actionTargetIdentityUncertain(target seam.JobTarget) (bool, error) {
	var uncertain bool
	err := s.withActions(target, func(dir string) error {
		damageDir := filepath.Join(dir, "damage")
		files, err := os.Open(damageDir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			uncertain = true
			s.actionMutationLog(slog.LevelWarn, "job action damage directory unavailable", "module", "jobs", "job_id", target.JobID, "cause", err.Error(), "effect", "prior target identity remains unknown")
			return nil
		}
		defer files.Close()
		for {
			entries, readErr := files.ReadDir(64)
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				if filepath.Ext(entry.Name()) == ".jsonl" {
					uncertain = true
					continue
				}
				if filepath.Ext(entry.Name()) != ".json" {
					continue
				}
				uncertain = true
				path := filepath.Join(damageDir, entry.Name())
				info, statErr := entry.Info()
				if statErr != nil || info.Size() > filestore.MaxLineBytes {
					s.actionMutationLog(slog.LevelWarn, "job action damage manifest unavailable", "module", "jobs", "job_id", target.JobID, "manifest", entry.Name(), "effect", "prior target identity remains unknown")
					continue
				}
				raw, err := os.ReadFile(path)
				var damage actionDamage
				valid := err == nil && json.Unmarshal(raw, &damage) == nil && damage.Target == target && damage.Digest != "" &&
					((damage.Version == 1 && damage.Original == "history-"+damage.Digest+".jsonl") ||
						(damage.Version == 2 && (damage.Original == defaultActionHistory || validActionSegment(damage.Original))))
				if !valid {
					s.actionMutationLog(slog.LevelWarn, "job action damage manifest unavailable", "module", "jobs", "job_id", target.JobID, "manifest", entry.Name(), "effect", "prior target identity remains unknown")
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				uncertain = true
				s.actionMutationLog(slog.LevelWarn, "job action damage directory unreadable", "module", "jobs", "job_id", target.JobID, "cause", readErr.Error(), "effect", "prior target identity remains unknown")
				return nil
			}
		}
	})
	return uncertain, err
}
