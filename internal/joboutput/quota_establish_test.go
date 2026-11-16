package joboutput

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowReserved holds the retained-quota reading open until released, the way
// a large jobs folder read under start-up load does.
type slowReserved struct {
	*jobs.Store
	reading chan struct{}
	release chan struct{}
	reads   atomic.Int32
}

func (r *slowReserved) OutputReserved(ctx context.Context) (int64, int64, error) {
	if r.reads.Add(1) == 1 {
		close(r.reading)
	}
	<-r.release
	return r.Store.OutputReserved(ctx)
}

// A quota reading that outlasts a job's short open deadline must not fail the
// job: the reading started at start-up is not cancelled by a caller giving up,
// a job opening meanwhile waits for it, its output is captured, and no later
// capture reads the retained jobs again.
func TestOpenWaitsForQuotaEstablishedAtStart(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	repo := jobs.NewStore(h, nil)
	slow := &slowReserved{Store: repo, reading: make(chan struct{}), release: make(chan struct{})}
	out := NewStore(h, objects.Store{}, slow, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}
	admit := func(name string) seam.JobTarget {
		v, e := repo.Admit(context.Background(), seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: seam.OpaqueID(name), ToolCallID: seam.OpaqueID("tool-" + name)}})
		if e != nil {
			t.Fatal(e)
		}
		return v.Job.JobTarget
	}
	early, waiting, later := admit("early"), admit("waiting"), admit("later")

	established := make(chan error, 1)
	go func() { established <- out.EstablishQuota(context.Background()) }()
	<-slow.reading

	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	_, err = out.Open(short, early, owner)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an open past its own deadline should report that deadline, got %v", err)
	}

	opened := make(chan seam.JobOutputCapture, 1)
	openErr := make(chan error, 1)
	go func() {
		c, e := out.Open(context.Background(), waiting, owner)
		openErr <- e
		opened <- c
	}()
	close(slow.release)
	if err := <-established; err != nil {
		t.Fatalf("quota reading was ended by a caller that gave up: %v", err)
	}
	if err := <-openErr; err != nil {
		t.Fatalf("job opened during the quota reading failed: %v", err)
	}
	capture := <-opened
	capture.Offer(seam.JobStdout, []byte("hello"))
	coverage, err := capture.Finish(context.Background(), true)
	if err != nil || coverage.RetainedBytes != 5 || coverage.DroppedBytes != 0 || !coverage.Closed {
		t.Fatalf("output of the waiting job was not captured: %+v %v", coverage, err)
	}

	next, err := out.Open(context.Background(), later, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.Finish(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if n := slow.reads.Load(); n != 1 {
		t.Fatalf("retained jobs were read %d times; the quota is read once at start", n)
	}
}
