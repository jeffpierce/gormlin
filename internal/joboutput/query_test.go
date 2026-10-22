package joboutput

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Real SQLite/object-store support for the paging boundary, using production
// publication writers to retain a gap immediately before the final segment.
func TestReadPartBoundaryPreservesSegmentAndUnknownTailEndsPaging(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "ledger.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repository := jobs.NewStore(l, log)
	owner := seam.HostProcessIdentity{MachineID: "synthetic-machine", PID: 1, CreationToken: "synthetic-creation"}
	admission, err := repository.Admit(ctx, seam.JobStartIntent{
		Producer:      seam.JobProducer{PrincipalID: "principal", HostID: "host", OperationID: "operation", ToolCallID: "call"},
		RequestDigest: "query-fixture", Owner: owner, Command: seam.JobCommand{Command: "never-executed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	target := admission.Job.JobTarget
	store := NewStore(l, objects.Store{Root: filepath.Join(root, "objects")}, repository, log)
	capture, err := store.Open(ctx, target, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Finish(ctx, false)
	// 127 retained parts, then one gap: that gap fills the 128th page slot.
	for i := 0; i < seam.JobOutputQueryParts-1; i++ {
		if err = store.publishChunk(ctx, target, outputChunk{start: int64(i), source: seam.JobStdout, data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	gapStart := int64(seam.JobOutputQueryParts - 1)
	if err = store.recordGap(ctx, target, outputChunk{start: gapStart, source: seam.JobStdout, data: []byte("?")}, lossQueue); err != nil {
		t.Fatal(err)
	}
	if err = store.publishChunk(ctx, target, outputChunk{start: gapStart + 1, source: seam.JobStderr, data: []byte("Z")}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Abandon(ctx, target); err != nil {
		t.Fatal(err)
	}
	page, err := store.Read(ctx, seam.JobOutputQuery{JobTarget: target})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Parts) != seam.JobOutputQueryParts || page.NextCursor != gapStart+1 || !page.HasMore {
		t.Fatalf("incorrect boundary page: parts=%d cursor=%d more=%v", len(page.Parts), page.NextCursor, page.HasMore)
	}
	last := page.Parts[len(page.Parts)-1]
	if !last.Gap || last.Start != gapStart || last.End != gapStart+1 {
		t.Fatalf("last page slot should contain only the gap: %+v", last)
	}
	next, err := store.Read(ctx, seam.JobOutputQuery{JobTarget: target, Cursor: page.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Parts) != 1 || next.Parts[0].Gap || string(next.Parts[0].Data) != "Z" || next.Parts[0].Source != seam.JobStderr {
		t.Fatalf("unvisited retained segment lost: %+v", next.Parts)
	}
	if next.NextCursor != gapStart+2 || next.HasMore || !next.Coverage.UnknownTail || !next.Coverage.Closed {
		t.Fatalf("unknown tail incorrectly extends paging: %+v", next)
	}
	end, err := store.Read(ctx, seam.JobOutputQuery{JobTarget: target, Cursor: next.NextCursor})
	if err != nil || end.HasMore || len(end.Parts) != 0 || end.NextCursor != next.NextCursor || !end.Coverage.UnknownTail {
		t.Fatalf("finished cursor is not stable: %+v, %v", end, err)
	}
}
