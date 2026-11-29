package joboutput

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureRig is one jobs home with a job repository and an output store on it.
type captureRig struct {
	t     *testing.T
	h     *homes.Homes
	repo  *jobs.Store
	out   *Store
	log   *lockedBuffer
	owner seam.HostProcessIdentity
	n     int
}

func newCaptureRig(t *testing.T) *captureRig {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	buf := &lockedBuffer{}
	repo := jobs.NewStore(h, nil)
	out := NewStore(h, objects.Store{}, repo, slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &captureRig{t: t, h: h, repo: repo, out: out, log: buf, owner: seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}}
}

func (r *captureRig) admit() seam.JobTarget {
	r.t.Helper()
	r.n++
	name := "job" + string(rune('a'+r.n))
	v, err := r.repo.Admit(context.Background(), seam.JobStartIntent{Owner: r.owner, Producer: seam.JobProducer{Kind: "agent", OperationID: seam.OpaqueID(name), ToolCallID: seam.OpaqueID("tool-" + name)}})
	if err != nil {
		r.t.Fatal(err)
	}
	return v.Job.JobTarget
}

// retain records a closed capture of reserved bytes on a new command job, as an
// earlier process would have left it.
func (r *captureRig) retain(reserved int64) {
	r.t.Helper()
	t := r.admit()
	row := seam.JobOutputCoverage{JobTarget: t, ReservedBytes: reserved, ReservedChunks: 1, Closed: true, DrainComplete: true}
	if err := r.repo.RecordOutput(context.Background(), t, row); err != nil {
		r.t.Fatal(err)
	}
}
