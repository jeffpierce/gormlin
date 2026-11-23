package joboutput

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Two output Stores on the same Jobs authority must spend one remaining quota,
// rather than both seeding and consuming the same final bytes.
func TestSharedQuotaAcrossHomes(t *testing.T) {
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
	r1, r2 := jobs.NewStore(h1, nil), jobs.NewStore(h2, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}
	create := func(repo *jobs.Store, name string) seam.JobRecord {
		v, e := repo.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: seam.OpaqueID(name), ToolCallID: seam.OpaqueID("tool-" + name)}})
		if e != nil {
			t.Fatal(e)
		}
		return v.Job
	}
	for i := 0; i < 32; i++ {
		job := create(r1, string(rune('a'+i)))
		reserved := int64(seam.JobOutputPerJobBytes)
		if i == 31 {
			reserved -= 10
		}
		row := seam.JobOutputCoverage{JobTarget: job.JobTarget, ReservedBytes: reserved, ReservedChunks: 1, Closed: true, DrainComplete: true}
		if err := r1.RecordOutput(ctx, job.JobTarget, row); err != nil {
			t.Fatal(err)
		}
	}
	first, second := create(r1, "first"), create(r2, "second")
	o1, o2 := NewStore(h1, objects.Store{}, r1, nil), NewStore(h2, objects.Store{}, r2, nil)
	// The retained output is read in the background at start; a capture does not wait for it.
	if err := o1.EstablishQuota(ctx); err != nil {
		t.Fatal(err)
	}
	c1, err := o1.Open(ctx, first.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := o2.Open(ctx, second.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var a, b seam.JobOutputCoverage
	var ea, eb error
	wg.Add(2)
	go func() { defer wg.Done(); c1.Offer(seam.JobStdout, []byte("12345678")); a, ea = c1.Finish(ctx, true) }()
	go func() { defer wg.Done(); c2.Offer(seam.JobStdout, []byte("12345678")); b, eb = c2.Finish(ctx, true) }()
	wg.Wait()
	if ea != nil || eb != nil {
		t.Fatalf("finish: %v; %v", ea, eb)
	}
	if a.ReservedBytes+b.ReservedBytes != 8 || a.RetainedBytes+b.RetainedBytes != 8 || a.DroppedBytes+b.DroppedBytes != 8 {
		t.Fatalf("shared remaining quota was not enforced: %+v %+v", a, b)
	}
	// Once both owners finish, a later capture must reconstruct the charge
	// from retained jobs instead of silently recovering the spent bytes.
	third := create(r1, "third")
	c3, err := o1.Open(ctx, third.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	c3.Offer(seam.JobStdout, []byte("12345678"))
	last, err := c3.Finish(ctx, true)
	if err != nil || last.ReservedBytes != 0 || last.DroppedBytes != 8 {
		t.Fatalf("retained charge was not restored: %+v %v", last, err)
	}
}
