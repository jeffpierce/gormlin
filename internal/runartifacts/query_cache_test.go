package runartifacts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type catalogCounts struct{ work, evidence, review, git int64 }

func countsOf(s *Store) catalogCounts {
	return catalogCounts{s.stats.workBuilds.Load(), s.stats.evidenceBuilds.Load(), s.stats.reviewReads.Load(), s.stats.gitRuns.Load()}
}

func smallCostFixture(t *testing.T) *costFixture {
	return newCostFixture(t, costShape{Tasks: 4, FilesPerTask: 2, RunCommandJobs: 2, OtherJobFiles: 5, FileBytes: 1 << 10})
}

func groupOf(reply seam.RunArtifactsReply, path string) seam.RunArtifactGroup {
	for _, file := range reply.Files {
		if file.Path == path {
			return file.Group
		}
	}
	return ""
}

// An unchanged run answers with the same snapshot and no owner read, Git run
// or rebuild; a job file written for another run re-reads only the run's
// command jobs and keeps the snapshot.
func TestCatalogUnchangedRunIsNotRebuilt(t *testing.T) {
	f := smallCostFixture(t)
	first := f.query(t, true)
	before := countsOf(f.store)
	if before.work != 1 || before.evidence != 1 || before.git != 1 || before.review != 1 {
		t.Fatalf("first read counts = %+v, want one of each", before)
	}
	again := f.query(t, false)
	if again.SnapshotID != first.SnapshotID || countsOf(f.store) != before {
		t.Fatalf("unchanged read rebuilt: snapshot %s -> %s, counts %+v -> %+v", first.SnapshotID, again.SnapshotID, before, countsOf(f.store))
	}
	if err := f.homes.Jobs.Write(jobfiles.Job{ID: "unrelated-goal", Kind: "goal", State: jobfiles.StateRunning, CreatedAt: time.Now(), Body: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	third := f.query(t, false)
	if third.SnapshotID != first.SnapshotID || countsOf(f.store) != before {
		t.Fatalf("an unrelated job file rebuilt the catalog: %+v -> %+v", before, countsOf(f.store))
	}
	t.Logf("unchanged read: %s", f.lastRead())
}

// Each source the catalog shows invalidates exactly its part.
func TestCatalogChangesInvalidateTheirPart(t *testing.T) {
	f := smallCostFixture(t)
	first := f.query(t, true)
	base := countsOf(f.store)

	// Evidence: a transcript status that settles differently rebuilds the evidence part only.
	f.store.setTranscriptIssues(costRun, []seam.RunArtifactIssue{{Source: "transcripts", Identity: "conversation", Code: "source_read_failed"}})
	reply := f.query(t, false)
	now := countsOf(f.store)
	if reply.SnapshotID == first.SnapshotID || now.evidence != base.evidence+1 || now.work != base.work || reply.FileCount != nil {
		t.Fatalf("evidence change: snapshot reused=%v counts %+v -> %+v file_count=%v", reply.SnapshotID == first.SnapshotID, base, now, reply.FileCount)
	}
	t.Logf("evidence change: %s", f.lastRead())

	// A command job of the run that gains output rebuilds the evidence part.
	f.writeRunJob(t, "run-job-late")
	reply = f.query(t, false)
	if after := countsOf(f.store); after.evidence != now.evidence+1 || after.work != now.work || len(reply.Resources) != f.shape.RunCommandJobs+1 {
		t.Fatalf("command job change: counts %+v -> %+v resources=%d", now, after, len(reply.Resources))
	}
	now = countsOf(f.store)

	// The working tree publishes no change: a plain read keeps the catalog, a refresh observes it.
	landed := "pkg01/file00.go"
	if groupOf(reply, landed) != seam.RunArtifactCommitted {
		t.Fatalf("%s group = %q, want committed", landed, groupOf(reply, landed))
	}
	if err := os.WriteFile(filepath.Join(f.repo, filepath.FromSlash(landed)), []byte("edited outside Gormlin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if plain := f.query(t, false); plain.SnapshotID != reply.SnapshotID || countsOf(f.store) != now {
		t.Fatalf("a plain read observed the working tree: %+v -> %+v", now, countsOf(f.store))
	}
	refreshed := f.query(t, true)
	after := countsOf(f.store)
	if after.work != now.work+1 || after.git != now.git+1 || after.review != now.review || groupOf(refreshed, landed) != seam.RunArtifactUncommitted {
		t.Fatalf("refresh: counts %+v -> %+v group=%q", now, after, groupOf(refreshed, landed))
	}
	t.Logf("refresh: %s", f.lastRead())
	now = after

	// A publication kept in the run's job body rebuilds the work part.
	path := "pkg00/published.txt"
	if err := os.WriteFile(filepath.Join(f.repo, path), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(publicationRecord{ID: "pub-late", Principal: "p", Run: costRun, Task: "task-00", Attempt: "attempt-00", Created: time.Now().UTC(),
		Versions: []versionRecord{{ID: "version-late", LocationID: canonicalLocationID(f.repo, "workspace", path), Intent: "workspace", Repository: f.repo, Path: path, Digest: "d"}}})
	if err := f.runs.AppendRunPublication(context.Background(), costRun, record); err != nil {
		t.Fatal(err)
	}
	reply = f.query(t, false)
	if after := countsOf(f.store); after.work != now.work+1 || groupOf(reply, path) != seam.RunArtifactUncommitted {
		t.Fatalf("publication: counts %+v -> %+v group=%q", now, after, groupOf(reply, path))
	}
	t.Logf("publication: %s", f.lastRead())
}

// writeRunJob starts a command job of the run through the command-job store, the one writer of command job files
// (its jobs-by-run index learns of the job from that write), and gives it output.
func (f *costFixture) writeRunJob(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	store := f.store.jobs.(commandJobs).Store
	admitted, err := store.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "p", HostID: "host", Kind: "tool",
		OperationID: seam.OpaqueID(id + "-op"), ToolCallID: seam.OpaqueID(id + "-call"), Upstream: &seam.JobUpstream{RunID: costRun}}})
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	if err = store.RecordOutput(ctx, target, seam.JobOutputCoverage{JobTarget: target, RetainedBytes: 1, ReservedBytes: 2, ReservedChunks: 1, LossReasons: []string{}}); err != nil {
		t.Fatal(err)
	}
}
