package joboutput

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// newFixture admits one never-executed job in a temp data root and returns the
// output store over it.
func newFixture(t *testing.T) (context.Context, *Store, seam.JobTarget, seam.HostProcessIdentity) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	l := &ledger.Ledger{}
	l.UseHomes(h)
	repository := jobs.NewStore(l, log)
	owner := seam.HostProcessIdentity{MachineID: "synthetic-machine", PID: 1, CreationToken: "synthetic-creation"}
	admission, err := repository.Admit(context.Background(), seam.JobStartIntent{
		Producer: seam.JobProducer{PrincipalID: "principal", HostID: "host", OperationID: "operation", ToolCallID: "call"},
		Owner:    owner, Command: seam.JobCommand{Command: "never-executed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return context.Background(), NewStore(l, objects.Store{}, repository, log), admission.Job.JobTarget, owner
}

// Production append and gap writers retain a gap immediately before the final
// segment, to check the paging boundary.
func TestReadPartBoundaryPreservesSegmentAndUnknownTailEndsPaging(t *testing.T) {
	ctx, store, target, owner := newFixture(t)
	opened, err := store.Open(ctx, target, owner)
	if err != nil {
		t.Fatal(err)
	}
	c := opened.(*capture)
	// 127 retained parts, then one gap: that gap fills the 128th page slot.
	for i := 0; i < seam.JobOutputQueryParts-1; i++ {
		if err = c.publishChunk(outputChunk{start: int64(i), source: seam.JobStdout, data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	gapStart := int64(seam.JobOutputQueryParts - 1)
	c.mu.Lock()
	c.gapAndUnlock(outputChunk{start: gapStart, source: seam.JobStdout, data: []byte("?")}, lossQueue)
	if err = c.publishChunk(outputChunk{start: gapStart + 1, source: seam.JobStderr, data: []byte("Z")}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Finish(ctx, false); err != nil {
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
