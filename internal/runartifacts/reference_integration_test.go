package runartifacts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type referenceJobs struct {
	record                    seam.JobRecord
	deleted, deleteDuringRead bool
	reads                     int
}

func (r *referenceJobs) Get(context.Context, seam.JobTarget) (seam.JobRecord, error) {
	if r.deleted {
		return seam.JobRecord{}, &jobs.Error{Code: seam.CodeJobMissing}
	}
	return r.record, nil
}
func (r *referenceJobs) JobsForRun(context.Context, seam.OpaqueID) ([]seam.JobRecord, error) {
	if r.deleted {
		return nil, nil
	}
	return []seam.JobRecord{r.record}, nil
}
func (r *referenceJobs) Read(_ context.Context, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	r.reads++
	if r.deleteDuringRead {
		r.deleted = true
		return seam.JobOutputPage{}, os.ErrNotExist
	}
	if query.MaxBytes != 32<<10 || query.JobTarget != r.record.JobTarget {
		return seam.JobOutputPage{}, errors.New("unbounded or unqualified read")
	}
	return seam.JobOutputPage{Parts: []seam.JobOutputPart{{Data: []byte("output")}}, HasMore: true, NextCursor: query.Cursor + 6}, nil
}

func evidenceOpenCommand(snapshot seam.RunArtifactsReply, row seam.RunArtifactFile) seam.RunArtifactsOpenCommand {
	return seam.RunArtifactsOpenCommand{CommandID: seam.NewOpaqueID(), RunID: snapshot.RunID, SnapshotID: snapshot.SnapshotID,
		ArtifactID: row.ArtifactID, SourceID: row.Action.SourceID, VersionID: row.Action.VersionID, Action: "open"}
}

func TestFinishedEvidenceReferencesLargeOutputAndSurvivesDeletion(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	src := &stateSources{state: "completed"}
	first, _ := startedStore(root, src, logger)
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	exit := int64(7)
	j := &referenceJobs{record: seam.JobRecord{JobTarget: target, State: seam.JobTerminal,
		JobStartIntent: seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "p", Upstream: &seam.JobUpstream{RunID: "r"}}},
		Exit:           &seam.JobProcessExit{RootExited: true, GroupEmpty: true, OutputDrainComplete: true, RootExitCode: &exit},
		Output:         &seam.JobOutputCoverage{JobTarget: target, RetainedBytes: 88 << 20, Closed: true, DrainComplete: true}}}
	first.jobs = j
	out, err := first.RefreshRunEvidence(ctx, "r")
	if err != nil || !out.Recorded || out.Bytes != 0 || j.reads != 0 {
		t.Fatalf("refresh %+v %v, reads %d", out, err, j.reads)
	}
	if n := countFiles(t, first.objects.Root); n != 0 {
		t.Fatalf("stored %d objects", n)
	}
	record, err := os.Stat(filepath.Join(first.evidenceDir(), "r.json"))
	if err != nil || record.Size() > 8<<10 {
		t.Fatalf("not a metadata-sized record: %v %v", record, err)
	}
	if !strings.Contains(log.String(), "decision=referenced reason=retained_job_output bytes=92274688") {
		t.Fatalf("missing DEBUG decision: %s", log.String())
	}
	s, reader := startedStore(root, src, logger)
	s.jobs = j
	if out, err := s.RefreshRunEvidence(ctx, "r"); err != nil || !out.Unchanged || j.reads != 0 || reader.loads != 0 {
		t.Fatalf("restart %+v %v", out, err)
	}
	snapshot := truthQuery(t, s)
	var output, transcript seam.RunArtifactFile
	for _, row := range snapshot.Files {
		if row.ExitCode != nil {
			output = row
		}
		if c := row.ReferenceCoordinate; c != nil && c.ConversationID == "first" {
			transcript = row
		}
	}
	if output.ExitCode == nil || *output.ExitCode != 7 || transcript.Action == nil {
		t.Fatalf("rows %+v", snapshot.Files)
	}
	op := evidenceOpenCommand(snapshot, output)
	p := seam.SurfaceEndpoint{PrincipalID: "p"}
	if _, err := s.OpenRunArtifact(ctx, seam.SurfaceEndpoint{PrincipalID: "other"}, op); err == nil || j.reads != 0 {
		t.Fatalf("foreign principal: reads %d err %v", j.reads, err)
	}
	got, err := s.OpenRunArtifact(ctx, p, op)
	if err != nil || got.State != "loaded" || got.OutputPage == nil || j.reads != 1 {
		t.Fatalf("open %+v %v", got, err)
	}
	j.deleteDuringRead = true
	cursor := got.OutputPage.NextCursor
	op.CommandID, op.OutputCursor = "next", &cursor
	if got, err := s.OpenRunArtifact(ctx, p, op); err != nil || got.State != "deleted" || got.ErrorCode != "" {
		t.Fatalf("deleted output %+v %v", got, err)
	}
	reader.missing = true
	if got, err := s.OpenRunArtifact(ctx, p, evidenceOpenCommand(snapshot, transcript)); err != nil || got.State != "deleted" || got.ErrorCode != "" {
		t.Fatalf("deleted transcript %+v %v", got, err)
	}
	deleted := 0
	for _, row := range truthQuery(t, s).Files {
		if row.State == seam.RunArtifactStateDeleted {
			deleted++
		}
	}
	if deleted != 2 || strings.Contains(log.String(), "level=WARN") {
		t.Fatalf("deleted %d, logs %s", deleted, log.String())
	}
}

func TestLegacyEvidenceRemainsOpenableAndBackfillsOmittedReferences(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := &stateSources{state: "completed"}
	s, _ := startedStore(root, src, slog.New(slog.DiscardHandler))
	ref, err := s.objects.Put(ctx, []byte("old copied output"), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	old := evidenceRecord{Schema: legacyEvidenceRecordSchema, RunID: "r", RunRevision: 1, RunState: "completed",
		Exports: []exportRecord{{ID: "old", Artifact: "artifact", Source: "source", Run: "r", Principal: "p", Resource: "job", Attempt: "attempt", Kind: "job_output", Path: "old-output.json", Digest: ref.Digest, Media: ref.MediaType, Size: ref.Size}}}
	if err := os.MkdirAll(s.evidenceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.evidenceDir(), "r.json"), []byte(mustJSON(old)), 0o600); err != nil {
		t.Fatal(err)
	}
	before := truthQuery(t, s)
	if len(before.Files) != 1 || before.Files[0].State != "retained" {
		t.Fatalf("legacy rows: %+v", before.Files)
	}
	if out, err := s.RefreshRunEvidence(ctx, "r"); err != nil || !out.Recorded || out.Unchanged || out.Bytes != 0 {
		t.Fatalf("backfill: %+v %v", out, err)
	}
	after := truthQuery(t, s)
	if len(after.Files) != 3 {
		t.Fatalf("missing backfill rows: %+v", after.Files)
	}
	got, err := s.OpenRunArtifact(ctx, seam.SurfaceEndpoint{PrincipalID: "p"}, evidenceOpenCommand(before, before.Files[0]))
	if err != nil || got.ErrorCode != "editor_unconfigured" {
		t.Fatalf("legacy open %+v %v", got, err)
	}
	_, path, err := retainedViewPath(filepath.Dir(s.objects.Root), ref.Digest, "old-output.json")
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "old copied output" {
		t.Fatalf("legacy bytes %q %v", body, err)
	}
}
