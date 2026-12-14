package bridge

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// StatePushWindow is the coalescing window: changes to one (topic, scope) inside it become one
	// push carrying the latest revision, so a burst of frame appends in a turn is one push.
	StatePushWindow = 100 * time.Millisecond
	// StateSequenceCap bounds the per-(topic, scope) sequence map. At the cap the oldest scope is
	// dropped (its next push restarts at 1, which the page reads as a gap and resyncs once) and the
	// drop is logged.
	StateSequenceCap = 4096
)

type stateKey struct {
	topic seam.StateTopic
	scope string
}

type stateSeq struct {
	sequence int64
	at       time.Time
}

// pendingState is one retained change. failures counts its failed posts;
// firstCause and lastCause are the first and the latest one's error text.
type pendingState struct {
	revision   int64
	failures   uint64
	firstCause string
	lastCause  string
}

// statePublisher retains one invalidation per (topic, scope) until its post
// succeeds or the page retires. One owned worker coalesces changes and retries
// failed posts; it never polls state or overlaps transport calls. A successful
// post is transport acceptance, not a renderer acknowledgement.
type statePublisher struct {
	ch            seam.PageChannel
	log           *slog.Logger
	viewerFrames  *viewerFrameStream
	deliveryReady <-chan struct{} // viewers release delivery after queuing full Ready

	mu      sync.Mutex
	pending map[stateKey]pendingState
	seqs    map[stateKey]*stateSeq
	running bool
	closed  bool
	stop    chan struct{}
	workers sync.WaitGroup
	retired sync.Once
}

func newStatePublisher(ch seam.PageChannel, log *slog.Logger) *statePublisher {
	return &statePublisher{ch: ch, log: log, pending: map[stateKey]pendingState{},
		seqs: map[stateKey]*stateSeq{}, stop: make(chan struct{})}
}

// Changed implements the existing StateChangeSink contract. A caller that
// owns a retained invalidation can use TryChanged to detect page retirement.
func (p *statePublisher) Changed(topic seam.StateTopic, scope string, revision int64) {
	p.TryChanged(topic, scope, revision)
}

// TryChanged reports whether the invalidation was enqueued before retirement.
// It does not mean the transport or renderer accepted it; an enqueued change
// can still retire with its page under the existing page-lifetime contract.
func (p *statePublisher) TryChanged(topic seam.StateTopic, scope string, revision int64) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	key := stateKey{topic, scope}
	latest := p.pending[key]
	latest.revision = revision
	p.pending[key] = latest
	if !p.running {
		p.running = true
		p.workers.Add(1)
		go p.run()
	}
	return true
}

// Stop fences admission and cancels the worker's coalescing/backoff wait. A
// post already admitted owns its body until it returns; Close joins that body.
func (p *statePublisher) Stop() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.pending = nil
		close(p.stop)
	}
	p.mu.Unlock()
}

func (p *statePublisher) Close() {
	p.Stop()
	p.workers.Wait()
	p.retired.Do(func() {
		p.log.Info("state.push.retired", "module", string(seam.ModulePoll),
			"receipt", true, "decision", "publisher_bodies_joined")
	})
}

func (p *statePublisher) nextLocked(key stateKey) (int64, stateKey, bool) {
	seq := p.seqs[key]
	var evicted stateKey
	didEvict := false
	if seq == nil {
		if len(p.seqs) >= StateSequenceCap {
			evicted = p.evictOldestLocked()
			didEvict = true
		}
		seq = &stateSeq{}
		p.seqs[key] = seq
	}
	seq.sequence++
	seq.at = time.Now()
	return seq.sequence, evicted, didEvict
}

func (p *statePublisher) evictOldestLocked() stateKey {
	var oldest stateKey
	var oldestAt time.Time
	first := true
	for key, seq := range p.seqs {
		if first || seq.at.Before(oldestAt) {
			oldest, oldestAt, first = key, seq.at, false
		}
	}
	delete(p.seqs, oldest)
	return oldest
}
