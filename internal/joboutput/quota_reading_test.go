package joboutput

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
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

type quotaRig struct {
	t     *testing.T
	h     *homes.Homes
	repo  *jobs.Store
	out   *Store
	log   *lockedBuffer
	owner seam.HostProcessIdentity
	n     int
}

func newQuotaRig(t *testing.T) *quotaRig {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	buf := &lockedBuffer{}
	repo := jobs.NewStore(h, nil)
	out := NewStore(h, objects.Store{}, repo, slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &quotaRig{t: t, h: h, repo: repo, out: out, log: buf, owner: seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "creation"}}
}

func (r *quotaRig) admit() seam.JobTarget {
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
func (r *quotaRig) retain(reserved int64) {
	t := r.admit()
	row := seam.JobOutputCoverage{JobTarget: t, ReservedBytes: reserved, ReservedChunks: 1, Closed: true, DrainComplete: true}
	if err := r.repo.RecordOutput(context.Background(), t, row); err != nil {
		r.t.Fatal(err)
	}
}

func (r *quotaRig) writeGoal(id string) {
	body, _ := json.Marshal(map[string]string{"n": id})
	now := time.Now().UTC()
	job := jobfiles.Job{ID: id, Kind: "goal", State: "running", CreatedAt: now, UpdatedAt: now, Body: body}
	if err := r.h.Jobs.Write(job); err != nil {
		r.t.Fatal(err)
	}
}

func (r *quotaRig) reserved() (int64, int64) {
	q, release, err := retainOutputQuota(r.h.Jobs.AuthorityID())
	if err != nil {
		r.t.Fatal(err)
	}
	defer release()
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.bytes, q.chunks
}

// A capture opens at once while the reading of retained jobs is blocked, its
// output is kept, and the reading then adds what it finds without counting the
// capture twice.
func TestOpenNeverWaitsForQuotaReading(t *testing.T) {
	r := newQuotaRig(t)
	r.retain(1000)
	reading, release := make(chan struct{}), make(chan struct{})
	real := r.out.scan
	var once sync.Once
	r.out.scan = func(ctx context.Context, kind string, visit func(jobfiles.RetainedEntry) error) (jobfiles.RetainedStamp, jobfiles.RetainedScanCounts, error) {
		once.Do(func() { close(reading) })
		<-release
		return real(ctx, kind, visit)
	}
	established := make(chan error, 1)
	go func() { established <- r.out.EstablishQuota(context.Background()) }()
	<-reading

	first, second := r.admit(), r.admit()
	short, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, err := r.out.Open(short, first, r.owner)
	if err != nil {
		t.Fatalf("open during the quota reading: %v", err)
	}
	c1.Offer(seam.JobStdout, []byte("hello"))
	cov, err := c1.Finish(short, true)
	if err != nil || cov.RetainedBytes != 5 || cov.DroppedBytes != 0 {
		t.Fatalf("output was not captured during the reading: %+v %v", cov, err)
	}
	c2, err := r.out.Open(short, second, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c2.Finish(short, true); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(r.log.String(), "job output capture opened before quota reading finished"); n != 1 {
		t.Fatalf("the open-before-reading line should be logged once per boot, got %d:\n%s", n, r.log.String())
	}
	close(release)
	if err := <-established; err != nil {
		t.Fatal(err)
	}
	if b, c := r.reserved(); b != 1005 || c != 2 {
		t.Fatalf("reserved after the reading = %d bytes %d chunks; want the retained 1000/1 plus the capture's 5/1", b, c)
	}
	if !strings.Contains(r.log.String(), "job output quota established") {
		t.Fatalf("no established line:\n%s", r.log.String())
	}
}

// Goal and DAG envelopes written while the reading runs, and a command
// streaming output meanwhile, move the jobs stamp but do not restart the
// reading: it finishes in one pass.
func TestQuotaReadingIgnoresOtherWritesAndOwnOutput(t *testing.T) {
	r := newQuotaRig(t)
	r.retain(700)
	real := r.out.scan
	// A command that started before the reading is read by it, but counted by its own captures.
	streaming, err := r.out.Open(context.Background(), r.admit(), r.owner)
	if err != nil {
		t.Fatal(err)
	}
	streaming.Offer(seam.JobStdout, []byte("1234567890"))
	time.Sleep(100 * time.Millisecond) // the chunk's reservation reaches the job file before the reading
	r.out.scan = func(ctx context.Context, kind string, visit func(jobfiles.RetainedEntry) error) (jobfiles.RetainedStamp, jobfiles.RetainedScanCounts, error) {
		var once sync.Once
		return real(ctx, kind, func(e jobfiles.RetainedEntry) error {
			once.Do(func() { // writes land while the scan is running
				r.writeGoal("goal-1")
				r.writeGoal("dag-run-1")
				streaming.Offer(seam.JobStdout, []byte("abc"))
				time.Sleep(50 * time.Millisecond) // let the publish write the job file
			})
			return visit(e)
		})
	}
	if err := r.out.EstablishQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	logs := r.log.String()
	if !strings.Contains(logs, "passes=1 restarts=0 restart_causes=none") || !strings.Contains(logs, "jobs_written_during_reading=true") {
		t.Fatalf("reading restarted or never saw the writes:\n%s", logs)
	}
	if _, err := streaming.Finish(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if b, c := r.reserved(); b != 713 || c < 2 {
		t.Fatalf("reserved = %d/%d; want the retained 700/1 plus the stream's 13 bytes counted once", b, c)
	}
}

// A listing that changes while it is read restarts the reading, at most
// maxSeedPasses times, each restart logged; the failure is retried, never a
// refusal to capture.
func TestQuotaReadingRestartsAreBounded(t *testing.T) {
	r := newQuotaRig(t)
	calls := 0
	r.out.scan = func(ctx context.Context, kind string, visit func(jobfiles.RetainedEntry) error) (jobfiles.RetainedStamp, jobfiles.RetainedScanCounts, error) {
		calls++
		return jobfiles.RetainedStamp{}, jobfiles.RetainedScanCounts{Listed: 1}, jobfiles.ErrRetainedChanged // listed one, visited none
	}
	var stats seedStats
	q, release, _ := retainOutputQuota(r.h.Jobs.AuthorityID())
	defer release()
	if _, err := r.out.readRetained(context.Background(), q, &stats); err == nil {
		t.Fatal("a listing that never settles should fail the reading, not pass")
	}
	if calls != maxSeedPasses || stats.restarts() != maxSeedPasses-1 {
		t.Fatalf("calls=%d restarts=%d; want %d passes", calls, stats.restarts(), maxSeedPasses)
	}
	if n := strings.Count(r.log.String(), "job output quota reading restarted"); n != maxSeedPasses-1 || !strings.Contains(r.log.String(), "cause=retained_listing_changed") {
		t.Fatalf("each restart should log its cause, got %d:\n%s", n, r.log.String())
	}
	// Captures are never refused meanwhile.
	c, err := r.out.Open(context.Background(), r.admit(), r.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Finish(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

// The bound still holds: retained output at the total drops new output as a
// global_quota gap and logs a WARN when the reading lands.
func TestQuotaBoundEnforcedAfterReading(t *testing.T) {
	r := newQuotaRig(t)
	for i := 0; i < 32; i++ {
		r.retain(seam.JobOutputPerJobBytes)
	}
	if err := r.out.EstablishQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.log.String(), "level=WARN msg=\"job output quota exceeded by retained output\"") {
		t.Fatalf("no WARN for the exceeded bound:\n%s", r.log.String())
	}
	c, err := r.out.Open(context.Background(), r.admit(), r.owner)
	if err != nil {
		t.Fatal(err)
	}
	c.Offer(seam.JobStdout, []byte("12345678"))
	cov, err := c.Finish(context.Background(), true)
	if err != nil || cov.ReservedBytes != 0 || cov.DroppedBytes != 8 {
		t.Fatalf("output past the bound was kept: %+v %v", cov, err)
	}
}
