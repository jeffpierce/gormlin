package runartifacts

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type countedTranscripts struct {
	truthTranscripts
	loads int
}

func (c *countedTranscripts) ArtifactTranscript(ctx context.Context, coordinate seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error) {
	c.loads++
	return c.truthTranscripts.ArtifactTranscript(ctx, coordinate)
}

// startedStore is one process's run artifacts over a data root that outlives it.
func startedStore(root string, sources RunSources, log *slog.Logger) (*Store, *countedTranscripts) {
	reader := &countedTranscripts{}
	s := &Store{mem: newMemory(), sources: sources, jobs: truthJobs{}, objects: objects.Store{Root: filepath.Join(root, "objects")}, log: log}
	s.transcripts, s.transcriptTargets = reader, reader
	return s, reader
}

// A finished run's evidence is exported once: the next start reads its record instead of the run (no transcript is
// loaded or copied), and the Board still lists the same files. A change of the run's revision exports it again
// (a DEBUG decision with its cause, no WARN: it is the design, not a problem, and nobody can act on it) and copies
// nothing whose bytes did not change (gormlin_bugs:270).
func TestFinishedRunEvidenceIsRecordedAcrossStarts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sources := &stateSources{state: "completed"}
	first, _ := startedStore(root, sources, slog.New(slog.NewTextHandler(io.Discard, nil)))
	out, err := first.RefreshRunEvidence(ctx, "r")
	if err != nil || !out.Recorded || out.Unchanged || out.Bytes != 0 {
		t.Fatalf("first export: %+v %v", out, err)
	}
	before := truthQuery(t, first)
	if len(before.Files) != 2 {
		t.Fatalf("first start lists %d files, want 2 transcripts", len(before.Files))
	}

	logs := &bytes.Buffer{}
	second, reader := startedStore(root, sources, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if out, err = second.RefreshRunEvidence(ctx, "r"); err != nil || !out.Unchanged || reader.loads != 0 {
		t.Fatalf("restart refresh: %+v %v, transcripts loaded %d times", out, err, reader.loads)
	}
	after := truthQuery(t, second)
	if len(after.Files) != len(before.Files) {
		t.Fatalf("after restart the Board lists %d files, want %d", len(after.Files), len(before.Files))
	}
	for i := range before.Files {
		if after.Files[i].Action == nil || after.Files[i].Action.SourceID != before.Files[i].Action.SourceID {
			t.Fatalf("file %d lost its source across the restart: %+v vs %+v", i, after.Files[i], before.Files[i])
		}
	}

	sources.revision = 2
	if out, err = second.RefreshRunEvidence(ctx, "r"); err != nil || out.Unchanged || !out.Recorded || out.Bytes != 0 {
		t.Fatalf("changed run: %+v %v", out, err)
	}
	if !strings.Contains(logs.String(), "level=DEBUG msg=\"run evidence export\"") || !strings.Contains(logs.String(), "cause=run_changed_after_export") {
		t.Fatalf("a re-export has no DEBUG decision with its cause:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("a re-export of a changed run is not an operator problem, but it warned:\n%s", logs.String())
	}
	third, reader := startedStore(root, sources, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if out, err = third.RefreshRunEvidence(ctx, "r"); err != nil || !out.Unchanged || reader.loads != 0 {
		t.Fatalf("the rewritten record is not at the new revision: %+v %v", out, err)
	}
}
