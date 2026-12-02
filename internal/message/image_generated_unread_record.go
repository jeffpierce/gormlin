package message

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unreadRepeatWarnAt is how many separate operations must find one stored
// image temporarily unreadable before it is a WARN: from then on every turn
// carrying it sends the note, which an operator can fix.
const unreadRepeatWarnAt = 3

// Bound the tracked objects. Discard old one-off failures before refusing a
// new object; never evict a permanent ERROR or an emitted WARN just to make room.
const unreadRecordLimit = 4096

const unreadWarnAfter = 30 * time.Second

// Keep only this many IDs per object. Completed operations cannot redispatch,
// so they can be dropped without changing the accumulated distinct count.
// If all slots are occupied by live operations, do not evict a live ID and
// accidentally double-count it. The recovery then reports a lower bound.
const unreadOperationLimit = 64

var generatedImageReaderErrorReported atomic.Bool

type unreadOutage struct {
	first, last  time.Time
	seen         map[seam.OpaqueID]struct{}
	operations   int
	warned       bool
	countBounded bool
}

type unreadWarning struct {
	image      unreadImage
	operations int
}

type unreadRecovery struct {
	uri          string
	operations   int
	countBounded bool
}

// unreadEvents is what one request's reads add to the record.
type unreadEvents struct {
	readerMissing *unreadImage
	countBounded  []string
	lost          []unreadImage    // first permanent read failure in this process: ERROR
	sustained     []unreadWarning  // a temporary failure reached the count or duration threshold: WARN
	recovered     []unreadRecovery // a warned outage ended with a good read: INFO
	saturated     bool             // the record became full just now: one INFO
}

// generatedUnreadRecord remembers, for the life of the process and keyed by
// object URI (whatever conversation carries it), which objects were reported
// lost and which are in a temporary outage.
type generatedUnreadRecord struct {
	mu        sync.Mutex
	lost      map[string]struct{}
	outages   map[string]*unreadOutage
	saturated bool
}

// record counts this operation for each unread object (a tool-loop redispatch
// of the same operation counts once) and ends the outage of each object read.
func (r *generatedUnreadRecord) record(operation seam.OpaqueID, u generatedUnread) unreadEvents {
	return r.recordAt(operation, u, time.Time{})
}

func (r *generatedUnreadRecord) recordAt(operation seam.OpaqueID, u generatedUnread, now time.Time) unreadEvents {
	return r.recordWithLive(operation, u, now, nil)
}

// live reports whether an operation can still redispatch. The caller owns its
// view of active operations for the duration of this call.
func (r *generatedUnreadRecord) recordWithLive(operation seam.OpaqueID, u generatedUnread, now time.Time, live func(seam.OpaqueID) bool) (ev unreadEvents) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.IsZero() {
		now = time.Now()
	}
	for _, uri := range u.read {
		if outage, ok := r.outages[uri]; ok {
			delete(r.outages, uri)
			if outage.warned {
				ev.recovered = append(ev.recovered, unreadRecovery{uri: uri, operations: outage.operations, countBounded: outage.countBounded})
			}
		}
	}
	for _, image := range u.images {
		if image.code == reasonImageStoreUnavailable {
			// Wiring is shared by every object, including objects never tracked.
			if generatedImageReaderErrorReported.CompareAndSwap(false, true) {
				ev.readerMissing = &image
			}
			continue
		}
		if _, reported := r.lost[image.uri]; reported {
			continue
		}
		outage, tracked := r.outages[image.uri]
		if !tracked && !r.room(&ev) {
			continue
		}
		if image.permanent() {
			delete(r.outages, image.uri)
			if r.lost == nil {
				r.lost = map[string]struct{}{}
			}
			r.lost[image.uri] = struct{}{}
			ev.lost = append(ev.lost, image)
			continue
		}
		if !tracked {
			if r.outages == nil {
				r.outages = map[string]*unreadOutage{}
			}
			outage = &unreadOutage{first: now, seen: map[seam.OpaqueID]struct{}{}}
			r.outages[image.uri] = outage
		}
		outage.last = now
		if _, seen := outage.seen[operation]; seen {
			continue
		}
		if len(outage.seen) >= unreadOperationLimit && live != nil {
			for id := range outage.seen {
				if !live(id) {
					delete(outage.seen, id)
				}
			}
		}
		if len(outage.seen) >= unreadOperationLimit {
			if !outage.countBounded {
				outage.countBounded = true
				ev.countBounded = append(ev.countBounded, image.uri)
			}
			continue
		}
		outage.seen[operation] = struct{}{}
		outage.operations++
		operations := outage.operations
		// A later failed read must confirm the timed streak; a solitary
		// failure might already have healed without another observation.
		if !outage.warned && (operations >= unreadRepeatWarnAt || (operations >= 2 && now.Sub(outage.first) >= unreadWarnAfter)) {
			outage.warned = true
			ev.sustained = append(ev.sustained, unreadWarning{image: image, operations: operations})
		}
	}
	return ev
}

// room reports whether a new object can be tracked; the first refusal marks
// the record saturated, once per process.
func (r *generatedUnreadRecord) room(ev *unreadEvents) bool {
	if len(r.lost)+len(r.outages) < unreadRecordLimit {
		return true
	}
	// An old, unwarned entry is expendable. Reported entries are retained so
	// a later failure without an intervening good read cannot WARN twice.
	var oldest string
	var at time.Time
	found := false
	for uri, outage := range r.outages {
		if !outage.warned && (!found || outage.last.Before(at)) {
			oldest, at, found = uri, outage.last, true
		}
	}
	if found {
		delete(r.outages, oldest)
		return true
	}
	if !r.saturated {
		r.saturated, ev.saturated = true, true
	}
	return false
}
