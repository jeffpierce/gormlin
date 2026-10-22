package managedbroker

import (
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"sync"
)

type callback struct {
	once        sync.Once
	participant *Participant
	reply       func(any, error)
	credited    bool
}

func (b *broker) reserveCallbackLocked(p *Participant, reply func(any, error)) (func(any, error), bool) {
	if p.spec.Kind != "dispatch" || len(p.callbacks) >= 8 || b.callbacks >= 128 {
		return nil, false
	}
	unused := 0
	for other := range b.participants {
		if other != p && !other.released && other.spec.Kind == "dispatch" && len(other.callbacks) == 0 {
			unused++
		}
	}
	if b.callbacks+1+unused > 128 {
		return nil, false
	}
	cb := &callback{participant: p, reply: reply, credited: true}
	p.callbacks[cb] = true
	b.callbacks++
	b.record(p, "callback_reserved", "none")
	return cb.respond, true
}

func (cb *callback) respond(value any, err error) {
	cb.once.Do(func() {
		p := cb.participant
		b := p.broker
		defer func() {
			b.owner.mu.Lock()
			cb.releaseLocked()
			b.owner.signalLocked()
			b.owner.mu.Unlock()
			if recover() != nil {
				b.owner.mu.Lock()
				b.failLocked(failure("callback_reply_panicked"))
				b.owner.mu.Unlock()
			}
		}()
		cb.reply(value, err)
	})
}

func (cb *callback) releaseLocked() {
	if !cb.credited {
		return
	}
	cb.credited = false
	p, b := cb.participant, cb.participant.broker
	delete(p.callbacks, cb)
	b.callbacks--
	if p.released && len(p.callbacks) == 0 && !b.fences[p.thread] {
		delete(b.participants, p)
	}
}

type rejection struct {
	reply func(any, error)
	err   error
}

func (b *broker) rejectLocked(event managedprocess.Event, cause string) {
	if event.Reply == nil {
		return
	}
	select {
	case b.rejections <- rejection{event.Reply, failure(cause)}:
	default:
		b.failLocked(failure("rejection_queue_exceeded"))
	}
}

func (b *broker) writeRejections() {
	for {
		select {
		case <-b.done:
			return
		case r := <-b.rejections:
			func() {
				defer func() {
					if recover() != nil {
						b.owner.mu.Lock()
						b.failLocked(failure("rejection_writer_panicked"))
						b.owner.mu.Unlock()
					}
				}()
				r.reply(nil, r.err)
			}()
		}
	}
}
