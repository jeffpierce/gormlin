package storagesweep

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The run evidence prune runs from the sweep unless Admin turned it off, and every pass that ran it
// leaves one receipt line with the counts.
func TestRunEvidencePruneRunsByDefaultAndStopsWhenKept(t *testing.T) {
	e := newEnv(t)
	calls := 0
	e.sw.cfg.Evidence = func(_ context.Context, minAge, _ time.Duration) (EvidenceReport, error) {
		calls++
		if minAge != EvidenceMinAge {
			t.Fatalf("min age %v", minAge)
		}
		return EvidenceReport{FilesConsidered: 10, FilesRemoved: 3, ObjectsRemoved: 3, ViewsDeduped: 1, BytesConsidered: 1000, BytesFreed: 400, KeptReferenced: 2, KeptNewest: 4}, nil
	}
	reply := e.sweep()
	row := kindRow(t, reply, KindRunEvidence)
	if calls != 1 || row.Deleted != 4 || row.BytesBefore != 1000 || row.BytesAfter != 600 || reply.Deleted != 4 || reply.BytesBefore != 0 {
		t.Fatalf("calls %d row %+v reply %+v", calls, row, reply)
	}
	logs := e.logs.String()
	for _, want := range []string{`msg="storage run evidence pruned"`, "files_considered=10", "files_removed=3", "bytes_freed=400", "kept_referenced=2", "elapsed_ms="} {
		if !strings.Contains(logs, want) {
			t.Fatalf("receipt lacks %s:\n%s", want, logs)
		}
	}
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24, KeepSupersededRunTranscripts: true})
	if reply = e.sweep(); calls != 1 || len(reply.Kinds) != 0 {
		t.Fatalf("pruned with the setting off: calls %d reply %+v", calls, reply)
	}
}
