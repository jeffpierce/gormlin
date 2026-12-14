package workexecution

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// failingPublisher refuses the first fails publications with a retryable error, then publishes as the rig does.
type failingPublisher struct {
	rigPublisher
	mu    *sync.Mutex
	fails *int
}

func (p failingPublisher) PublishJobResult(ctx context.Context, id seam.OpaqueID, revision uint64) (seam.JobResultPublication, error) {
	p.mu.Lock()
	fail := *p.fails > 0
	if fail {
		*p.fails--
	}
	p.mu.Unlock()
	if fail {
		return seam.JobResultPublication{}, errors.New("conversation inbox is busy")
	}
	return p.rigPublisher.PublishJobResult(ctx, id, revision)
}

// Review finding 2 (r_review): recovery logged its idle INFO before delivery, and a retryable publication
// failure then armed the retry. Idle is said once, when the pass ends with nothing armed.
func TestRetryablePublicationFailureLogsNoIdleUntilDelivered(t *testing.T) {
	r := newRecoveryRig(t)
	r.add("plain", 5, plainJob)
	r.add("owed", 1, owedJob)
	fails := 1
	r.e.jobPublisher = failingPublisher{rigPublisher: rigPublisher{r}, mu: &sync.Mutex{}, fails: &fails}
	r.pass() // boot catch-up: queued, publication refused
	armed := !r.e.retry.next().IsZero()
	t.Logf("after the refused publication: idle INFO count=%d, recovery timer armed=%v, published=%v", len(r.idleInfos()), armed, r.publishedCounts())
	if n := len(r.idleInfos()); n != 0 || !armed {
		t.Fatalf("idle INFO count=%d, recovery timer armed=%v; want no idle INFO and the retry armed", n, armed)
	}
	r.fire() // the clean pass
	t.Logf("after the clean pass: idle INFO count=%d, published=%v", len(r.idleInfos()), r.publishedCounts())
	if n := len(r.idleInfos()); n != 1 {
		t.Errorf("idle INFO count=%d after the clean pass; want exactly one", n)
	}
	if got := r.publishedCounts(); len(got) != 1 || got["job-result-owed-000"] != 1 {
		t.Errorf("published %v; want job-result-owed-000 once", got)
	}
	if passes, read := r.idleHour(); passes != 0 || read != 0 || len(r.idleInfos()) != 1 {
		t.Errorf("after delivery: %d passes read %d jobs; idle INFO count=%d", passes, read, len(r.idleInfos()))
	}
}
