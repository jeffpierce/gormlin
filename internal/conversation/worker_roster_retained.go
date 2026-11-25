package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workerRosterOrigins lists the worker assignments this process holds and
// refuses the page only for damaged retained evidence. Exact pending captures
// may use their loaded immutable admission as an unavailable row; all
// unrelated damaged evidence is fatal. Assignments being written while the
// list is read (agents at work) are not damage: the roster shows what the
// process holds, and a change during the read is shown by the next read.
//
// A walk's first page checks the whole retained inventory and the walk's later
// pages use that check (worker_roster_walk.go). The check costs what changed:
// the jobs home opens only files that changed since a scan last read them, and
// a child body already checked at that same read is not decoded again. The
// active assignment envelopes the scan saw are returned for the rows; when the
// home changed during the scan none are returned and each row reads its own.
func (s *Store) workerRosterOrigins(ctx context.Context, trace *rosterTrace) ([]childOriginRecord, map[seam.OpaqueID]jobfiles.Job, error) {
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return nil, nil, fmt.Errorf("worker assignment storage is unavailable")
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return nil, nil, err
	}
	started := time.Now()
	origins, err := s.childOriginList()
	trace.listed = time.Since(started)
	if err != nil {
		return nil, nil, err
	}
	known := make(map[seam.OpaqueID]bool, len(origins))
	for _, rec := range origins {
		known[rec.Admission.WorkOriginID] = true
	}
	checked := s.rosterChecks.snapshot()
	next := make(map[seam.OpaqueID]uint64, len(checked))
	envelopes := make(map[seam.OpaqueID]jobfiles.Job, len(origins))
	started = time.Now()
	// The roster shows only active assignments, so it reads the active home only. Scanning the archive too
	// (10,826 files on Jeff's install) opened every archived job only to drop it below, fought the boot-time
	// archived-jobs warm-up for the store lock, and made the first roster read take 96 s on 0.1.542
	// (board.read.failed source=roster at every boot). An archived file is named, not opened.
	stamp, counts, err := s.homes.Jobs.ScanRetainedHot(ctx, childJobKind, func(entry jobfiles.RetainedEntry) error {
		id := seam.OpaqueID(entry.ID)
		isPending := known[id] && checkPendingChildCaptureOrigin(root, id) != nil
		if entry.Problem != "" {
			if entry.Problem == jobfiles.RetainedUnreadable && isPending {
				return nil
			}
			return fmt.Errorf("retained jobs inventory is incomplete (%s)", entry.Problem)
		}
		if isPending && entry.Job.Kind != childJobKind {
			return fmt.Errorf("pending worker assignment %s has a conflicting retained kind", entry.ID)
		}
		if isPending {
			return nil
		}
		if entry.Archived || entry.Job.Kind != childJobKind {
			return nil
		}
		if entry.ReadSeq == 0 || checked[id] != entry.ReadSeq {
			var retained childOriginRecord
			if json.Unmarshal(entry.Job.Body, &retained) != nil || retained.Admission.WorkOriginID == "" || string(retained.Admission.WorkOriginID) != entry.ID {
				return fmt.Errorf("worker assignment %s is unreadable or has a conflicting origin", entry.ID)
			}
			trace.decoded++
		} else {
			trace.kept++
		}
		if entry.ReadSeq != 0 {
			next[id] = entry.ReadSeq
		}
		envelope := entry.Job
		envelope.Body = nil
		envelopes[id] = envelope
		return nil
	})
	trace.scan, trace.stamp, trace.scanned = counts, stamp, time.Since(started)
	if err != nil {
		return nil, nil, fmt.Errorf("read retained worker assignments: %w", err)
	}
	s.rosterChecks.replace(next)
	return origins, envelopes, ctx.Err()
}
