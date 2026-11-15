package jobfiles

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// scanDAGReplay never treats an unreadable envelope as proof of absence. The
// stamp covers every mediated create, replacement, placement and deletion.
func (s *Store) scanDAGReplay(ctx context.Context, req DAGReplayRequest) (found *Job, used, perRun int64, count int, stamp RetainedStamp, err error) {
	stamp, err = s.ScanRetained(ctx, func(item RetainedEntry) error {
		if item.Problem != "" {
			return fmt.Errorf("%w: retained inventory is incomplete", ErrDAGReplayUnconfirmed)
		}
		if item.Job.Kind != DAGReplayKind {
			return nil
		}
		r, decodeErr := validateDAGReplayRecord(item.Job)
		if decodeErr != nil {
			return decodeErr
		}
		if r.ReservedBytes > (1<<62)-used {
			return ErrDAGReplayUnconfirmed
		}
		used += r.ReservedBytes
		count++
		if req.RunID != "" && r.RunID == req.RunID {
			if r.ReservedBytes > (1<<62)-perRun {
				return ErrDAGReplayUnconfirmed
			}
			perRun += r.ReservedBytes
		}
		if r.PrincipalID == req.PrincipalID && r.CommandID == req.CommandID {
			if found != nil {
				return ErrDAGReplayUnconfirmed
			}
			copy := cloneJob(item.Job)
			found = &copy
		}
		return nil
	})
	return
}

// The delete path already owns root.mu. Preserve the run as evidence while an
// associated original command is unsettled. A broken inventory cannot prove
// that no command depends on the run, even if the broken item is not readable.
func (s *Store) refuseUnsettledDAGReplayLocked(run Job) error {
	if run.Kind != "dag" {
		return nil
	}
	// A failed original intent write can leave no file even after physical
	// I/O began. The root marker, not file absence, owns that uncertainty.
	for _, attempt := range s.uncertainWrites {
		if attempt.job.Kind != DAGReplayKind {
			continue
		}
		r, err := validateDAGReplayRecord(attempt.job)
		if err != nil || r.RunID == run.ID {
			return ErrDAGReplayUnconfirmed
		}
	}
	for _, folder := range []string{Folder, ArchiveFolder} {
		path, err := s.files.Path(folder)
		if err != nil {
			return fmt.Errorf("%w: retained inventory unavailable", ErrDAGReplayUnconfirmed)
		}
		entries, err := os.ReadDir(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("%w: retained inventory unavailable", ErrDAGReplayUnconfirmed)
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".json") {
				if strings.HasSuffix(strings.ToLower(name), ".json") {
					return ErrDAGReplayUnconfirmed
				}
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			if entry.IsDir() || !validID.MatchString(id) {
				return ErrDAGReplayUnconfirmed
			}
			var job Job
			if err := s.files.ReadJSON(folder+"/"+name, &job); err != nil || job.ID != id || job.Kind == "" || job.State == "" {
				return ErrDAGReplayUnconfirmed
			}
			if job.Kind != DAGReplayKind {
				continue
			}
			home, err := s.uniqueLocked(id, ".json")
			if err != nil || home != folder {
				return ErrDAGReplayUnconfirmed
			}
			r, err := validateDAGReplayRecord(job)
			if err != nil {
				return err
			}
			if r.RunID == run.ID && (r.Phase == "intent" || r.Phase == "not_started") {
				return fmt.Errorf("%w: run has an unsettled original command", ErrDAGReplayUnconfirmed)
			}
		}
	}
	return nil
}
