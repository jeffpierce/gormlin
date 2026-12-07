package joboutput

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// lossStalled: the job log took no write for offerStallBound while the
	// queue was full, so Offer stopped waiting and dropped. A full queue alone
	// is back-pressure, not loss. (Before 2026-12-07 a full queue dropped at
	// once as "queue_overflow"; older job files can still carry that reason.)
	lossStalled        = "publisher_stalled"
	lossJobQuota       = "job_quota"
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

	// Back-pressure (Offer waits for queue room). room shares mu; dequeued
	// counts chunks the worker has taken, so a waiter can tell a slow worker
	// (keeps taking) from a stalled one (takes nothing for stallBound).
	room         sync.Cond
	dequeued     uint64
	stallBound   time.Duration // zero means offerStallBound
	stalled      bool          // dropping until the worker takes another chunk
	stalledAt    uint64        // dequeued when the stall was declared
	stallDropped int64         // bytes dropped in the current stall
	waits        int64         // Offers that had to wait for room
	waited       time.Duration // total time Offers waited
	longestWait  time.Duration
}

// offerStallBound is a runaway guard, not a budget: how long a pipe reader
// waits for the job log to take one more chunk before it drops output. A
// slow disk (an antivirus scan on every open, a busy laptop) only slows the
// command, as a terminal does; the bound is there so a wedged disk cannot hold
// a pipe reader, and so a cancellation's drain, forever.
const offerStallBound = 5 * time.Second

func newCapture(store *Store, target seam.JobTarget) *capture {
	c := &capture{
		store: store, target: target, wake: make(chan struct{}, 1),
		done: make(chan struct{}), lossReasons: map[string]bool{},
		row: captureRow{target: target, lossReasons: []string{}},
	}
	c.room.L = &c.mu
	return c
}

var _ seam.JobOutputCapture = (*capture)(nil)

func (c *capture) Offer(source seam.JobOutputSource, data []byte) {
	if len(data) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.room.L == nil {
		c.room.L = &c.mu
	}
	if c.closed {
		return
	}
	for len(data) > 0 {
		n := len(data)
		if n > seam.JobOutputChunkBytes {
			n = seam.JobOutputChunkBytes
		}
		if source != seam.JobStdout && source != seam.JobStderr {
			c.observedThrough += int64(n)
			c.dropLocked(int64(n), lossInvalid)
			data = data[n:]
			continue
		}
		// Back-pressure: the reader waits, the pipe fills, the process waits
		// on its write. Nothing is dropped while the job log keeps taking
		// chunks. The offset is assigned after the wait, under mu, so the two
		// pipe readers still share one ordered address space.
		room := c.waitForRoomLocked(n)
		if c.closed {
			return // Finish ran while we waited: the adapter broke its contract; nothing more is observed
		}
		start := c.observedThrough
		c.observedThrough += int64(n)
		if !room {
			c.dropLocked(int64(n), lossStalled)
			c.stallDropped += int64(n)
		} else {
			c.enqueueLocked(outputChunk{start: start, source: source, data: append([]byte(nil), data[:n]...)})
			c.queueBytes += n
			c.signalPublisher()
		}
		data = data[n:]
	}
}

// waitForRoomLocked waits, releasing mu, until n more bytes fit in the queue.
// It reports false, without waiting, while a declared stall lasts, and
// declares one when the worker takes no chunk for the stall bound.
func (c *capture) waitForRoomLocked(n int) bool {
	if c.queueBytes+n <= seam.JobOutputQueueBytes {
		return true
	}
	if c.stalled && c.dequeued == c.stalledAt {
		return false
	}
	bound := c.stallBound
	if bound <= 0 {
		bound = offerStallBound
	}
	began := time.Now()
	progressAt, progress := began, c.dequeued
	defer func() {
		wait := time.Since(began)
		c.waits++
		c.waited += wait
		c.longestWait = max(c.longestWait, wait)
	}()
	for c.queueBytes+n > seam.JobOutputQueueBytes && !c.closed {
		if c.stalled && c.dequeued == c.stalledAt {
			return false // another pipe declared this stall while we waited; it pages once
		}
		if c.dequeued != progress {
			progressAt, progress = time.Now(), c.dequeued
		}
		remaining := bound - time.Since(progressAt)
		if remaining <= 0 {
			c.declareStallLocked(time.Since(progressAt))
			return false
		}
		timer := time.AfterFunc(remaining, func() {
			c.mu.Lock()
			c.room.Broadcast()
			c.mu.Unlock()
		})
		c.room.Wait()
		timer.Stop()
	}
	return true
}

// declareStallLocked is idempotent for one stall: a stall is identified by
// the worker progress it froze at, and only its first declaration pages and
// starts the dropped-byte count.
func (c *capture) declareStallLocked(waited time.Duration) {
	if c.stalled && c.stalledAt == c.dequeued {
		return
	}
	c.stalled, c.stalledAt, c.stallDropped = true, c.dequeued, 0
	if c.store == nil || c.store.log == nil {
		return
	}
	c.store.log.Error("job output publisher stalled", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
		"cause", "the job log took no chunk while the output queue was full", "waited_ms", waited.Milliseconds(),
		"queue_bytes", c.queueBytes, "observed_through", c.observedThrough, "stall_bound_ms", c.stallBoundOrDefault().Milliseconds(),
		"decision", "drop_until_the_log_takes_a_chunk", "loss_reason", lossStalled,
		"effect", "output offered during the stall becomes publisher_stalled gaps in this job's output")
}

func (c *capture) stallBoundOrDefault() time.Duration {
	if c.stallBound > 0 {
		return c.stallBound
	}
	return offerStallBound
}

// tookChunkLocked is the worker's progress: it frees queue room, wakes
// waiting readers and ends a declared stall.
func (c *capture) tookChunkLocked() {
	c.dequeued++
	c.room.Broadcast()
	if c.stalled {
		c.stalled = false
		if c.store != nil && c.store.log != nil {
			c.store.log.Info("job output publisher recovered", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
				"dropped_bytes", c.stallDropped, "loss_reason", lossStalled, "effect", "later output is retained again")
		}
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
		if c.room.L != nil {
			c.room.Broadcast()
		}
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
		c.tookChunkLocked()
		c.mu.Unlock()
		if err := c.publishChunk(chunk); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	c.readBackUnconfirmed()
	c.logBackPressure()
	if _, err := c.finishCapture(firstErr != nil); err != nil {
		c.store.log.Error("job final output coverage not persisted", "job_id", c.target.JobID, "cause", err.Error(), "effect", "capture and capacity retained for persistence retry")
	}
	close(c.done)
}

// logBackPressure is the receipt for a capture whose readers had to wait: the
// command was slowed so that its output could all be kept.
func (c *capture) logBackPressure() {
	c.mu.Lock()
	waits, waited, longest := c.waits, c.waited, c.longestWait
	c.mu.Unlock()
	if waits == 0 || c.store == nil || c.store.log == nil {
		return
	}
	c.store.log.Info("job output back-pressure applied", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
		"waits", waits, "waited_ms", waited.Milliseconds(), "longest_wait_ms", longest.Milliseconds(),
		"cause", "the command wrote faster than the job log took chunks", "effect", "the command's pipe writes waited; no output was dropped for it")
}
