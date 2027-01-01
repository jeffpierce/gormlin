package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowListRead is how long a list read (a worker roster page, the
// conversation list) may take before its line is written at INFO.
const slowListRead = 250 * time.Millisecond

// rosterTrace is what one roster page read did, for its one log line.
type rosterTrace struct {
	listed  time.Duration // reading the assignments this process holds
	scanned time.Duration // checking the retained jobs inventory
	scan    jobfiles.RetainedScanCounts
	stamp   jobfiles.RetainedStamp
	decoded int // child bodies decoded by this read
	kept    int // child bodies already checked at the same read of their file
	opened  int // rows whose assignment job file was opened for the row
	// inventoryFrom is computed (this page read the inventory), walk (it used its walk's) or walk_expired.
	inventoryFrom string
	walkID        string
}

// rosterBodyChecks are the child assignment bodies a roster scan decoded,
// each with the jobfiles read it came from (RetainedEntry.ReadSeq). A body
// listed again with the same read is not decoded again.
type rosterBodyChecks struct {
	mu   sync.Mutex
	seqs map[seam.OpaqueID]uint64
}

func (c *rosterBodyChecks) snapshot() map[seam.OpaqueID]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[seam.OpaqueID]uint64, len(c.seqs))
	for id, seq := range c.seqs {
		out[id] = seq
	}
	return out
}

func (c *rosterBodyChecks) replace(seqs map[seam.OpaqueID]uint64) {
	c.mu.Lock()
	c.seqs = seqs
	c.mu.Unlock()
}

// logRosterRead writes the page read's one line: at debug always, at INFO when
// it took longer than slowListRead. It names counts and identities only.
func (s *Store) logRosterRead(principal, parent seam.OpaqueID, cursor string, limit int, page seam.WorkerRosterPage, trace *rosterTrace, started time.Time, err error) {
	if s == nil || s.log == nil {
		return
	}
	elapsed := time.Since(started)
	level := slog.LevelDebug
	if elapsed >= slowListRead {
		level = slog.LevelInfo
	}
	outcome := "served"
	if err != nil {
		outcome = "failed"
	}
	s.log.Log(context.Background(), level, "conversation: worker roster read", "module", string(seam.ModuleConversation),
		"outcome", outcome, "principal_id", principal, "parent_conversation_id", parent, "cursor_present", cursor != "", "limit", limit,
		"rows", len(page.Rows), "next_cursor_present", page.NextCursor != "",
		"job_files_known", trace.scan.Listed, "job_files_read", trace.scan.Read, "job_files_kept", trace.scan.Kept, "archived_files_skipped", trace.scan.ArchivedSkipped,
		"child_bodies_decoded", trace.decoded, "child_bodies_kept", trace.kept, "row_job_files_opened", trace.opened,
		"jobs_revision", fmt.Sprintf("%s:%d", trace.stamp.Epoch, trace.stamp.Revision), "walk_id", trace.walkID, "inventory_source", trace.inventoryFrom,
		"assignments_ms", trace.listed.Milliseconds(), "inventory_ms", trace.scanned.Milliseconds(), "elapsed_ms", elapsed.Milliseconds())
}
