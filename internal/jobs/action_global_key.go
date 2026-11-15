package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// acquireGlobalActionKey holds only an in-flight same-key lease. It scans the
// job-owned authorities without s.mu, and retries a concurrent inventory move
// rather than creating a separate permanent cross-job ledger.
func (s *Store) acquireGlobalActionKey(ctx context.Context, target seam.JobTarget, principal, command seam.OpaqueID) (func(), error) {
	release, observation, err := s.acquireGlobalActionKeyForControl(ctx, target, principal, command)
	if err != nil {
		return nil, err
	}
	if observation != globalIdentityClear {
		release()
		if observation == globalIdentityConflict {
			return nil, jobErr(seam.CodeJobConflict, "action command identity already belongs to a different job")
		}
		return nil, jobErr(seam.CodeJobConflict, "global action history is unavailable")
	}
	return release, nil
}

type globalIdentityObservation string

const (
	globalIdentityClear    globalIdentityObservation = "clear"
	globalIdentityUnknown  globalIdentityObservation = "unknown"
	globalIdentityConflict globalIdentityObservation = "conflict"
)

// acquireGlobalActionKeyForControl keeps the lease even when another job's
// retained evidence is unavailable. The caller must prove the exact target's
// own identity and carry the uncertainty in the durable control receipt.
func (s *Store) acquireGlobalActionKeyForControl(ctx context.Context, target seam.JobTarget, principal, command seam.OpaqueID) (func(), globalIdentityObservation, error) {
	ctx, flush := actionNoticeContext(ctx)
	if s == nil || s.jobs == nil || s.files == nil {
		return nil, "", jobErr(seam.CodeJobInvalid, "job files are unavailable")
	}
	unlock, err := s.jobs.AcquireActionReplayKey(ctx, string(principal), string(command))
	if err != nil {
		return nil, "", err
	}
	var once sync.Once
	release := func() { once.Do(func() { unlock(); flush() }) }
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	for {
		version := s.jobs.InventoryVersion()
		observation, scanErr := s.scanGlobalActionKeyQualified(ctx, target, principal, command)
		if s.jobs.InventoryVersion() != version {
			if ctx.Err() != nil {
				release()
				return nil, "", ctx.Err()
			}
			// A busy inventory must not indefinitely delay a control. A proven
			// conflict is still evidence; otherwise preserve the moving-snapshot
			// uncertainty in the current receipt instead of guessing absence.
			if observation != globalIdentityConflict {
				observation = globalIdentityUnknown
			}
			scanErr = nil
		}
		if scanErr != nil {
			release()
			return nil, "", storeErr("verify global action replay identity", scanErr)
		}
		if observation == globalIdentityUnknown {
			s.actionScopedLog(ctx, slog.LevelWarn, "job action global replay identity unavailable", "module", "jobs", "receipt", true,
				"job_id", target.JobID, "command_id", command, "effect", "the exact target may be controlled with a qualified receipt")
		}
		handedOff = true
		return release, observation, nil
	}
}

func (s *Store) scanGlobalActionKey(ctx context.Context, target seam.JobTarget, principal, command seam.OpaqueID) (bool, error) {
	observation, err := s.scanGlobalActionKeyQualified(ctx, target, principal, command)
	if err != nil {
		return false, err
	}
	if observation == globalIdentityUnknown {
		return false, fmt.Errorf("global action history is unavailable")
	}
	return observation == globalIdentityConflict, nil
}

func (s *Store) scanGlobalActionKeyQualified(ctx context.Context, target seam.JobTarget, principal, command seam.OpaqueID) (globalIdentityObservation, error) {
	unknown := false
	for _, folder := range []string{jobfiles.Folder, jobfiles.ArchiveFolder} {
		path, err := s.files.Path(folder)
		if err != nil {
			unknown = true
			s.actionScopedLog(ctx, slog.LevelWarn, "job action retained folder unavailable", "module", "jobs", "folder", folder, "cause", err.Error())
			continue
		}
		dir, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unknown = true
			s.actionScopedLog(ctx, slog.LevelWarn, "job action retained folder unavailable", "module", "jobs", "folder", folder, "cause", err.Error())
			continue
		}
		conflict, incomplete, scanErr := s.scanGlobalActionFolder(ctx, dir, target, principal, command)
		closeErr := dir.Close()
		if scanErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			unknown = true
			s.actionScopedLog(ctx, slog.LevelWarn, "job action retained folder incomplete", "module", "jobs", "folder", folder, "cause", scanErr.Error())
			continue
		}
		if closeErr != nil {
			unknown = true
			s.actionScopedLog(ctx, slog.LevelWarn, "job action retained folder close failed", "module", "jobs", "folder", folder, "cause", closeErr.Error())
		}
		if conflict {
			return globalIdentityConflict, nil
		}
		unknown = unknown || incomplete
	}
	if unknown {
		return globalIdentityUnknown, nil
	}
	return globalIdentityClear, nil
}

func (s *Store) scanGlobalActionFolder(ctx context.Context, dir *os.File, target seam.JobTarget, principal, command seam.OpaqueID) (bool, bool, error) {
	unknown := false
	for {
		entries, readErr := dir.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return false, unknown, err
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			id := strings.TrimSuffix(entry.Name(), ".json")
			file, _, err := s.jobs.ReadRetained(id)
			if err != nil {
				unknown = true
				s.actionScopedLog(ctx, slog.LevelWarn, "job action retained evidence unavailable", "module", "jobs", "job_id", id, "cause", err.Error())
				continue
			}
			if file.Kind != Kind {
				continue
			}
			b, err := decodeBody(file, seam.JobTarget{})
			if err != nil {
				unknown = true
				s.actionScopedLog(ctx, slog.LevelWarn, "job action retained evidence unavailable", "module", "jobs", "job_id", id, "cause", err.Error())
				continue
			}
			// Valid admitted controls have the producer's principal. Unknown
			// legacy producer identity cannot safely be excluded.
			if b.Record.Producer.PrincipalID != "" && principal != "" && b.Record.Producer.PrincipalID != principal {
				continue
			}
			if b.Record.JobTarget == target {
				continue
			}
			found, err := s.otherJobHasActionKey(ctx, b, principal, command)
			if err != nil {
				if ctx.Err() != nil {
					return false, unknown, ctx.Err()
				}
				unknown = true
				s.actionScopedLog(ctx, slog.LevelWarn, "job action retained history unavailable", "module", "jobs", "job_id", id, "cause", err.Error())
				continue
			}
			if found {
				return true, unknown, nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			return false, unknown, nil
		}
		if readErr != nil {
			return false, unknown, readErr
		}
	}
}

func (s *Store) otherJobHasActionKey(ctx context.Context, b body, principal, command seam.OpaqueID) (bool, error) {
	target := b.Record.JobTarget
	var indexed actionJournalRecord
	var exists bool
	err := s.withActions(target, func(dir string) error {
		var err error
		indexed, exists, err = readActionIndex(dir, target, command)
		return err
	})
	indexErr := err
	if exists && indexed.Action.Receipt.Actor.Endpoint.PrincipalID == principal {
		return true, nil
	}
	// An absent index is not evidence of absence: the journal is authoritative.
	found, err := s.scanOtherActionKey(ctx, b, principal, command)
	// A valid retained record is positive identity evidence even if a later
	// record is damaged; never downgrade a known conflict to uncertainty.
	if found {
		return true, nil
	}
	if indexErr != nil {
		return false, storeErr("read retained action index", errors.Join(indexErr, err))
	}
	if err == nil {
		return false, s.globalActionDamageError(ctx, target)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// A writer-interrupted tail can often be completed from its exact index
	// and job-file anchor. Reconcile only when that evidence proves the bytes;
	// an opaque or unreadable history remains unknown, never an absent key.
	if repairErr := s.reconcileActionHistoryContext(ctx, target); repairErr != nil {
		return false, storeErr("read retained action history", errors.Join(err, repairErr))
	}
	found, err = s.scanOtherActionKey(ctx, b, principal, command)
	if found {
		return true, nil
	}
	if err != nil {
		return false, storeErr("read retained action history", err)
	}
	return false, s.globalActionDamageError(ctx, target)
}

// The target may have quarantined an opaque suffix and retained a clean
// readable prefix. A missing key in that prefix is still not proof of absence.
func (s *Store) globalActionDamageError(ctx context.Context, target seam.JobTarget) error {
	s.mu.Lock()
	defer func() { actionScopeAppend(ctx, s.detachMutation(func() {})...) }()
	unknown, err := s.actionTargetIdentityUncertain(target)
	if err != nil {
		return err
	}
	if unknown {
		return fmt.Errorf("retained action history contains unresolved damaged evidence")
	}
	return nil
}

func (s *Store) scanOtherActionKey(ctx context.Context, b body, principal, command seam.OpaqueID) (bool, error) {
	target := b.Record.JobTarget
	history, size, err := s.actionSnapshotRef(target, b.ActionAnchor != nil)
	if err != nil {
		return false, err
	}
	found := false
	err = scanActionReader(&actionSnapshot{store: s, target: target, history: history, size: size}, target, func(_ int64, row actionJournalRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row.Action.Receipt.CommandID == command && row.Action.Receipt.Actor.Endpoint.PrincipalID == principal {
			found = true
		}
		return nil
	})
	return found, err
}
