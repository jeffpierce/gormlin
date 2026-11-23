package joboutput

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A burst of output then silence must still produce a push after the last append (trailing fire), and not
// one push per line.
func TestOutputBurstThenSilencePushesAfterLastAppend(t *testing.T) {
	_, out, job, owner := outputFaultFixture(t)
	var mu sync.Mutex
	var pushes []time.Time
	old := notifyOutputAppended
	notifyOutputAppended = func(*Store) { mu.Lock(); pushes = append(pushes, time.Now()); mu.Unlock() }
	defer func() { notifyOutputAppended = old }()
	capture, err := out.Open(context.Background(), job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	const lines = 12
	for i := 0; i < lines; i++ {
		src := seam.JobStdout
		if i%2 == 1 {
			src = seam.JobStderr
		}
		capture.Offer(src, []byte("line\n"))
		time.Sleep(10 * time.Millisecond)
	}
	lastOffer := time.Now()
	time.Sleep(1200 * time.Millisecond) // silence, capture still open
	mu.Lock()
	n, last := len(pushes), time.Time{}
	if n > 0 {
		last = pushes[n-1]
	}
	mu.Unlock()
	if n < 2 || n >= lines {
		t.Fatalf("pushes = %d; want a leading and a trailing push, fewer than one per line (%d)", n, lines)
	}
	if last.Before(lastOffer.Add(-50 * time.Millisecond)) {
		t.Fatalf("last push %v precedes the last append %v: the burst's tail never pushed", last, lastOffer)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := capture.Finish(ctx, true); err != nil {
		t.Fatal(err)
	}
}
