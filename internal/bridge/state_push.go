package bridge

import (
	"errors"
	"io"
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

// statePublisher turns owners' Changed calls into coalesced state.changed pushes. A push that
// fails while the page is live is a Gormlin defect and is logged at ERROR with its topic, scope
// and sequence. Sequences advance on every publish and are never held back. There is no
// acknowledgement channel: the channel is in-process CEF messaging, so a post fails only when the
// page is not live, and that case is repaired by host.ready plus the latest-state replay. The
// residual is a failed post to a live page followed by silence on that topic.
type statePublisher struct {
	ch  seam.PageChannel
	log *slog.Logger

	mu      sync.Mutex
	pending map[stateKey]int64
	seqs    map[stateKey]*stateSeq
	timer   *time.Timer
}

func newStatePublisher(ch seam.PageChannel, log *slog.Logger) *statePublisher {
	return &statePublisher{ch: ch, log: log, pending: map[stateKey]int64{}, seqs: map[stateKey]*stateSeq{}}
}

// Changed records the latest revision for (topic, scope) and schedules one flush.
func (p *statePublisher) Changed(topic seam.StateTopic, scope string, revision int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.pending[stateKey{topic, scope}] = revision
	if p.timer == nil {
		p.timer = time.AfterFunc(StatePushWindow, p.flush)
	}
	p.mu.Unlock()
}

func (p *statePublisher) flush() {
	p.mu.Lock()
	batch := p.pending
	p.pending, p.timer = map[stateKey]int64{}, nil
	type out struct {
		push seam.StateChanged
	}
	pushes := make([]out, 0, len(batch))
	for key, revision := range batch {
		pushes = append(pushes, out{seam.StateChanged{Topic: key.topic, Scope: key.scope, Revision: revision, Sequence: p.nextLocked(key)}})
	}
	p.mu.Unlock()
	for _, item := range pushes {
		p.post(item.push)
	}
}

func (p *statePublisher) nextLocked(key stateKey) int64 {
	seq := p.seqs[key]
	if seq == nil {
		if len(p.seqs) >= StateSequenceCap {
			p.evictOldestLocked()
		}
		seq = &stateSeq{}
		p.seqs[key] = seq
	}
	seq.sequence++
	seq.at = time.Now()
	return seq.sequence
}

func (p *statePublisher) evictOldestLocked() {
	var oldest stateKey
	var oldestAt time.Time
	first := true
	for key, seq := range p.seqs {
		if first || seq.at.Before(oldestAt) {
			oldest, oldestAt, first = key, seq.at, false
		}
	}
	delete(p.seqs, oldest)
	p.log.Warn("state.push.sequence_cap_reached", "module", string(seam.ModulePoll), "cap", StateSequenceCap,
		"dropped_topic", string(oldest.topic), "dropped_scope", oldest.scope)
}

func (p *statePublisher) post(push seam.StateChanged) {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, seam.SchemaStateChanged, corr, push)
	err := p.ch.PostToPage(seam.ModulePoll, kind, payload)
	if err == nil {
		p.log.Debug("state.push.posted", "module", string(seam.ModulePoll), "topic", string(push.Topic), "scope", push.Scope,
			"sequence", push.Sequence, "revision", push.Revision)
		return
	}
	if errors.Is(err, io.ErrClosedPipe) {
		p.log.Info("state.push.page_closed", "module", string(seam.ModulePoll), "topic", string(push.Topic), "scope", push.Scope,
			"sequence", push.Sequence)
		return
	}
	p.log.Error("state.push.failed", "module", string(seam.ModulePoll), "topic", string(push.Topic), "scope", push.Scope,
		"sequence", push.Sequence, "cause", err.Error())
}
