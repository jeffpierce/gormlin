package message

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unreadRepeatWarnAt is how many separate operations must find one stored
// image temporarily unreadable before it is a WARN: from then on every turn
// carrying it sends the note, which an operator can fix.
const unreadRepeatWarnAt = 3

// unreadRecordLimit bounds the objects the process remembers. When it is
// full the record stops taking new objects (one INFO says so) and keeps the
// ones it has, so an object already reported is never reported again.
const unreadRecordLimit = 4096

type unreadOutage struct {
	image         unreadImage
	lastOperation seam.OpaqueID
	operations    int
	warned        bool
}

type unreadRecovery struct {
	uri        string
	operations int
}

// unreadEvents is what one request's reads add to the record.
type unreadEvents struct {
	lost      []unreadImage    // first time this process finds the object lost: ERROR
	sustained []unreadImage    // a temporary failure reached unreadRepeatWarnAt operations: WARN
	recovered []unreadRecovery // a warned outage ended with a good read: INFO
	saturated bool             // the record became full just now: one INFO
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
func (r *generatedUnreadRecord) record(operation seam.OpaqueID, u generatedUnread) (ev unreadEvents) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, uri := range u.read {
		if outage, ok := r.outages[uri]; ok {
			delete(r.outages, uri)
			if outage.warned {
				ev.recovered = append(ev.recovered, unreadRecovery{uri: uri, operations: outage.operations})
			}
		}
	}
	for _, image := range u.images {
		if _, reported := r.lost[image.uri]; reported {
			continue
		}
		outage, tracked := r.outages[image.uri]
		if !tracked && !r.room(&ev) {
			continue
		}
		if image.lost() {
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
			outage = &unreadOutage{}
			r.outages[image.uri] = outage
		}
		if outage.operations > 0 && outage.lastOperation == operation {
			continue
		}
		outage.image, outage.lastOperation, outage.operations = image, operation, outage.operations+1
		if outage.operations == unreadRepeatWarnAt && !outage.warned {
			outage.warned = true
			ev.sustained = append(ev.sustained, image)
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
	if !r.saturated {
		r.saturated, ev.saturated = true, true
	}
	return false
}
