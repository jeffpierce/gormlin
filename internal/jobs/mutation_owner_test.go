package jobs

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mutationReentrySink struct {
	store  *Store
	target seam.JobTarget
	owner  seam.HostProcessIdentity
	called atomic.Bool
	err    chan error
}

func (s *mutationReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	if s.called.CompareAndSwap(false, true) {
		_, err := s.store.MarkShutdown(context.Background(), s.target, s.owner)
		s.err <- err
	}
}

func TestCommandMutationAcrossStoresAndReentry(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h1, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h1.Close()
	defer h2.Close()
	a, b := NewStore(h1, nil), NewStore(h2, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}
	admitted, err := a.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: "operation", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	sink := &mutationReentrySink{store: b, target: target, owner: owner, err: make(chan error, 1)}
	h1.Jobs.SetStateChangeSink(sink)
	coverage := seam.JobOutputCoverage{JobTarget: target, ReservedBytes: 8, ReservedChunks: 1}
	done := make(chan error, 1)
	go func() { done <- a.RecordOutput(ctx, target, coverage) }()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification could not reenter command owner")
	}
	if err = <-sink.err; err != nil {
		t.Fatal(err)
	}
	row, err := b.Get(ctx, target)
	if err != nil || !row.ShutdownRequested || row.Output == nil || row.Output.ReservedBytes != 8 {
		t.Fatalf("updates lost: %+v %v", row, err)
	}

	// Contending writers to this same job must each reload after admission.
	var wg sync.WaitGroup
	wg.Add(2)
	errs := make(chan error, 2)
	go func() { defer wg.Done(); coverage.ReservedBytes = 16; errs <- a.RecordOutput(ctx, target, coverage) }()
	go func() { defer wg.Done(); _, e := b.MarkShutdown(ctx, target, owner); errs <- e }()
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	row, err = a.Get(ctx, target)
	if err != nil || !row.ShutdownRequested || row.Output == nil || row.Output.ReservedBytes != 16 {
		t.Fatalf("concurrent updates lost: %+v %v", row, err)
	}
	coverage.ReservedBytes = 8
	// A report that is behind the stored one is ignored, not refused; the reservation never goes down.
	if err := b.RecordOutput(ctx, target, coverage); err != nil {
		t.Fatalf("stale coverage was refused: %v", err)
	}
	row, err = a.Get(ctx, target)
	if err != nil || row.Output == nil || row.Output.ReservedBytes != 16 {
		t.Fatalf("stale coverage changed the retained charge: %+v %v", row, err)
	}
}
