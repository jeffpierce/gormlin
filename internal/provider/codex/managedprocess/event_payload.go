package managedprocess

import (
	"encoding/json"
	"sync/atomic"
)

// eventPayload bounds one immutable parameter frame while it moves through
// process, broker, and adapter queues. Clones share the same parameter bytes.
type eventPayload struct {
	refs    atomic.Int64
	release func()
}

type eventRef struct {
	payload  *eventPayload
	released atomic.Bool
}

func newEventRef(release func()) *eventRef {
	p := &eventPayload{release: release}
	p.refs.Store(1)
	return &eventRef{payload: p}
}

// Clone creates a queue-owned reference without copying a managed frame.
func (e Event) Clone() (Event, bool) {
	out := e
	if e.ref == nil {
		out.Params = append(json.RawMessage(nil), e.Params...)
		return out, true
	}
	if !e.ref.retain() {
		return Event{}, false
	}
	out.ref = &eventRef{payload: e.ref.payload}
	return out, true
}

func (r *eventRef) retain() bool {
	for {
		if r.released.Load() {
			return false
		}
		refs := r.payload.refs.Load()
		if refs <= 0 {
			return false
		}
		if !r.payload.refs.CompareAndSwap(refs, refs+1) {
			continue
		}
		if !r.released.Load() {
			return true
		}
		r.payload.releaseRef()
		return false
	}
}

func (p *eventPayload) releaseRef() {
	if p.refs.Add(-1) == 0 && p.release != nil {
		p.release()
	}
}

// Release drops this queue's reference. Every Clone must be released once.
func (e *Event) Release() {
	if e == nil || e.ref == nil || !e.ref.released.CompareAndSwap(false, true) {
		return
	}
	e.ref.payload.releaseRef()
	e.ref = nil
}
