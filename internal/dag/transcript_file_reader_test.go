package dag

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Exercise the Jobs lifecycle and artifact readers after transcript file
// authority is enabled. SQL body columns remain only as retained history.
func TestJobsFileBackedInvocationReaders(t *testing.T) {
	ctx := context.Background()
	f := newRetryDAGFixture(t)
	tx, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range conversation.TranscriptFileMigration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.c.EnableTranscriptFiles(ctx, filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	chain := f.first(t)
	chain.finish(t, chain.first, seam.OutcomeCompleted, "file-backed result")
	observation := chain.capture(t, chain.first)
	legacyBodyTx, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacyBodyTx.Exec(ctx, `UPDATE conversation_frames SET payload_json='{"legacy":"stale"}' WHERE operation_id=? AND event_key='result'`, string(chain.first.OperationID)); err != nil {
		_ = legacyBodyTx.Rollback()
		t.Fatal(err)
	}
	if err = legacyBodyTx.Commit(); err != nil {
		t.Fatal(err)
	}
	retryTx, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := retrySelectedInvocationTx(ctx, f.c, retryTx, f.attempt.WorkOriginID, observation)
	_ = retryTx.Rollback()
	if err != nil || selected == nil || selected.Invocation.Accepted.OperationID != chain.first.OperationID {
		t.Fatalf("file-backed retry source qualification: %+v %v", selected, err)
	}
	if err := f.d.Reconcile(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	view := f.view(t, f.run)
	if len(view.Tasks) != 1 || view.Tasks[0].State != string(seam.OutcomeCompleted) {
		t.Fatalf("file-backed closed result did not reconcile: %+v", view.Tasks)
	}
	targets, err := f.d.ResolveRunTranscriptTargets(ctx, f.run)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, target := range targets {
		if target.WorkOriginID == f.attempt.WorkOriginID && target.OperationID == chain.first.OperationID && target.Sequence == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("file-backed artifact reader omitted accepted worker target: %+v", targets)
	}
}
