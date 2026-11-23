package jobs

import (
	"context"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Coverage is recorded at an interval, so an older report can arrive after a newer one. It is ignored: the
// stored record stays whole (counts, durable_through, closed), the call succeeds and nothing is rewritten.
func TestRecordOutputIgnoresOlderCoverage(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	s := NewStore(h, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}
	admitted, err := s.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: "operation", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	newer := seam.JobOutputCoverage{JobTarget: target, ReservedBytes: 64, ReservedChunks: 4, RetainedBytes: 40, DurableThrough: 4, Closed: true}
	if err = s.RecordOutput(ctx, target, newer); err != nil {
		t.Fatal(err)
	}
	stamp := h.Jobs.RetainedStamp()
	older := seam.JobOutputCoverage{JobTarget: target, ReservedBytes: 32, ReservedChunks: 2, RetainedBytes: 20, DurableThrough: 2}
	if err = s.RecordOutput(ctx, target, older); err != nil {
		t.Fatalf("older coverage was refused: %v", err)
	}
	row, err := s.Get(ctx, target)
	if err != nil || row.Output == nil || !reflect.DeepEqual(*row.Output, newer) {
		t.Fatalf("older coverage replaced the stored one: %+v %v", row.Output, err)
	}
	if got := h.Jobs.RetainedStamp(); got != stamp {
		t.Fatalf("older coverage rewrote the job file: %+v -> %+v", stamp, got)
	}
}
