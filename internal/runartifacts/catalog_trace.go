package runartifacts

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogSlowRead is how long a catalog read may take before it is reported
// without the debug module: a page read on the bridge's diagnostic lane holds
// every request queued behind it for as long as it runs.
const catalogSlowRead = 200 * time.Millisecond

// catalogStats counts the expensive work of catalog reads in this process.
type catalogStats struct {
	workBuilds, evidenceBuilds, reviewReads, gitRuns atomic.Int64
}

// catalogTrace is one catalog read's record: what was answered from the
// cache, what was read again and why, and how long each stage took.
type catalogTrace struct {
	run                       seam.OpaqueID
	refresh                   bool
	started                   time.Time
	stages                    []string
	work, evidence            string
	gitRuns, paths            int
	repositories, reviewReads int
}

func newCatalogTrace(run seam.OpaqueID, refresh bool) *catalogTrace {
	return &catalogTrace{run: run, refresh: refresh, started: time.Now(), work: "cached", evidence: "cached"}
}

// stage records the time since started under name.
func (t *catalogTrace) stage(name string, started time.Time) {
	if t == nil {
		return
	}
	t.stages = append(t.stages, fmt.Sprintf("%s=%.1f", name, float64(time.Since(started).Microseconds())/1000))
}

func (s *Store) logCatalogRead(ctx context.Context, t *catalogTrace, snapshot catalogSnapshot, reused bool, err error) {
	elapsed := time.Since(t.started)
	attrs := []any{"run_id", t.run, "catalog_revision", snapshot.Revision, "snapshot_id", snapshot.SnapshotID, "refresh", t.refresh,
		"snapshot_reused", reused, "work_part", t.work, "evidence_part", t.evidence, "elapsed_ms", elapsed.Milliseconds(),
		"stages_ms", strings.Join(t.stages, ","), "git_status_runs", t.gitRuns, "repositories", t.repositories, "paths", t.paths,
		"review_reads", t.reviewReads, "files", len(snapshot.Files), "resources", len(snapshot.Resources), "issue_kinds", issueSummary(snapshot.Issues)}
	if err != nil {
		attrs = append(attrs, errorAttrs(err)...)
	}
	if elapsed >= catalogSlowRead {
		s.log.InfoContext(ctx, "run artifact catalog read was slow", append(attrs, "threshold_ms", catalogSlowRead.Milliseconds(),
			"effect", "requests queued behind this read on the bridge lane waited for it")...)
		return
	}
	s.log.DebugContext(ctx, "run artifact catalog read", attrs...)
}
