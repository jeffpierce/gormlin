package joboutput

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	lossQueue          = "queue_overflow"
	lossJobQuota       = "job_quota"
	lossGlobalQuota    = "global_quota"
	lossPublication    = "publication_failed"
	lossUnconfirmed    = "publication_unconfirmed"
	lossInvalid        = "invalid_source"
	lossUnobservedTail = "unobserved_tail"
)

type outputChunk struct {
	start  int64
	source seam.JobOutputSource
	data   []byte
}

// capture owns one job's bounded queue and its append worker. row is the
// coverage of what the worker has written; the fields below it belong to the
// producer side (Offer) and merge into row when the capture finishes.
type capture struct {
	store  *Store
	quota  *quotaOwner
	target seam.JobTarget
	queue  []outputChunk
	wake   chan struct{}
	done   chan struct{}

	finalized       bool       // Protected by finalizeMu.
	finalizeMu      sync.Mutex // Serializes persistence-only retries after drain.
	mu              sync.Mutex
	row             captureRow
	queueBytes      int
	observedThrough int64
	droppedBytes    int64
	lossReasons     map[string]bool
	closed          bool
	finishStarted   bool
	finishDrain     bool
	finishCoverage  seam.JobOutputCoverage
	ownerDone       func()
	uncertainBefore bool // the tail was already unobserved before the attempt in flight
	// unconfirmed holds chunks whose append returned an error: read back once at
	// the end. unconfirmedTotal counts all of them, kept or not. Only the worker
	// goroutine adds; mu guards the fields.
	unconfirmed      []outputChunk
	unconfirmedTotal int
	lastRecorded     time.Time // when the envelope last got coverage from this capture
}

func newCapture(store *Store, target seam.JobTarget) *capture {
	return &capture{
		store: store, target: target, wake: make(chan struct{}, 1),
		done: make(chan struct{}), lossReasons: map[string]bool{},
		row: captureRow{target: target, lossReasons: []string{}},
	}
}

var _ seam.JobOutputCapture = (*capture)(nil)

func (c *capture) Offer(source seam.JobOutputSource, data []byte) {
	if len(data) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	for len(data) > 0 {
		n := len(data)
		if n > seam.JobOutputChunkBytes {
			n = seam.JobOutputChunkBytes
		}
		start := c.observedThrough
		c.observedThrough += int64(n)
		part := append([]byte(nil), data[:n]...)
		if source != seam.JobStdout && source != seam.JobStderr {
			c.dropLocked(int64(n), lossInvalid)
		} else {
			if c.queueBytes+n > seam.JobOutputQueueBytes {
				c.dropLocked(int64(n), lossQueue)
			} else {
				c.enqueueLocked(outputChunk{start: start, source: source, data: part})
				c.queueBytes += n
				c.signalPublisher()
			}
		}
		data = data[n:]
	}
}

// enqueueLocked coalesces adjacent fragments from the same pipe. Small shell
// writes therefore consume queue capacity by bytes, not syscall count.
func (c *capture) enqueueLocked(chunk outputChunk) {
	last := len(c.queue) - 1
	if last >= 0 {
		previous := &c.queue[last]
		if previous.source == chunk.source && previous.start+int64(len(previous.data)) == chunk.start &&
			len(previous.data)+len(chunk.data) <= seam.JobOutputChunkBytes {
			previous.data = append(previous.data, chunk.data...)
			return
		}
	}
	c.queue = append(c.queue, chunk)
}

func (c *capture) signalPublisher() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *capture) dropLocked(bytes int64, reason string) {
	c.droppedBytes += bytes
	c.lossReasons[reason] = true
}

func (c *capture) Finish(ctx context.Context, drainComplete bool) (seam.JobOutputCoverage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if !c.finishStarted {
		c.finishStarted, c.finishDrain, c.closed = true, drainComplete, true
		c.signalPublisher()
	}
	c.mu.Unlock()
	select {
	case <-c.done:
		return c.persistFinal(ctx)
	case <-ctx.Done():
		return seam.JobOutputCoverage{}, ctx.Err()
	}
}

func (c *capture) Snapshot(context.Context) (seam.JobOutputCoverage, error) {
	return c.coverage(), nil
}

// coverage is the live view: what is written, plus what the producer side has
// observed or dropped before the worker caught up.
func (c *capture) coverage() seam.JobOutputCoverage {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.row
	row.lossReasons = append([]string{}, row.lossReasons...)
	if !row.closed {
		row.unobservedTail = true
		row.addReason(lossUnobservedTail)
	}
	coverage := row.coverage()
	if !c.closed {
		observed := c.observedThrough
		coverage.ObservedThrough = &observed
		coverage.DroppedBytes += c.droppedBytes
		coverage.LossReasons = mergeReasons(coverage.LossReasons, c.lossReasons)
	}
	return coverage
}

func mergeReasons(existing []string, additions map[string]bool) []string {
	seen := make(map[string]bool, len(existing)+len(additions))
	out := make([]string, 0, 8)
	for _, reason := range existing {
		if !seen[reason] && len(out) < 8 {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	for reason := range additions {
		if !seen[reason] && len(out) < 8 {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	return out
}

func (c *capture) publishLoop() {
	var firstErr error
	for {
		c.mu.Lock()
		if len(c.queue) == 0 {
			finished := c.closed
			c.mu.Unlock()
			if finished {
				break
			}
			<-c.wake
			continue
		}
		chunk := c.queue[0]
		c.queue[0] = outputChunk{}
		c.queue = c.queue[1:]
		if len(c.queue) == 0 {
			c.queue = nil
		}
		c.queueBytes -= len(chunk.data)
		c.mu.Unlock()
		if err := c.publishChunk(chunk); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	c.readBackUnconfirmed()
	if _, err := c.finishCapture(firstErr != nil); err != nil {
		c.store.log.Error("job final output coverage not persisted", "job_id", c.target.JobID, "cause", err.Error(), "effect", "capture and capacity retained for persistence retry")
	}
	close(c.done)
}
