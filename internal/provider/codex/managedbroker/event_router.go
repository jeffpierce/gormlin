package managedbroker

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

type retainedEvent struct {
	event  managedprocess.Event
	replay bool
}
type eventLane struct {
	queue   []retainedEvent
	running bool
}
type brokerEventRouter struct {
	broker   *broker
	mu       sync.Mutex
	changed  *sync.Cond
	lanes    map[string]*eventLane
	ready    []string
	closed   bool
	finished bool
	workers  sync.WaitGroup
}

func eventTurn(event managedprocess.Event) turnKey {
	var ids eventIdentity
	if json.Unmarshal(event.Params, &ids) != nil {
		return turnKey{}
	}
	if ids.ThreadID == "" {
		ids.ThreadID = ids.Thread.ID
	}
	if ids.TurnID == "" {
		ids.TurnID = ids.Turn.ID
	}
	return turnKey{ids.ThreadID, ids.TurnID}
}

func newEventRouter(b *broker) *brokerEventRouter {
	r := &brokerEventRouter{broker: b, lanes: make(map[string]*eventLane)}
	r.changed = sync.NewCond(&r.mu)
	// Reuse the existing concurrent participant resource bound, not a lifetime
	// turn limit. Queued frames retain the process's existing byte-budget leases.
	for range maxParticipants {
		r.workers.Add(1)
		go r.run()
	}
	return r
}

// Ownership transfers to the router. A thread's FIFO is independent of slow
// historical lookups for another thread. No I/O runs on the process reader.
func (r *brokerEventRouter) enqueue(event managedprocess.Event, replay bool) bool {
	key := eventTurn(event).thread
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		event.Release()
		return false
	}
	lane := r.lanes[key]
	if lane == nil {
		lane = &eventLane{}
		r.lanes[key] = lane
	}
	item := retainedEvent{event: event, replay: replay}
	if replay {
		at := 0
		for at < len(lane.queue) && lane.queue[at].replay {
			at++
		}
		lane.queue = append(lane.queue, retainedEvent{})
		copy(lane.queue[at+1:], lane.queue[at:])
		lane.queue[at] = item
	} else {
		lane.queue = append(lane.queue, item)
	}
	if !lane.running {
		lane.running = true
		r.ready = append(r.ready, key)
		r.changed.Signal()
	}
	r.mu.Unlock()
	return true
}

func (r *brokerEventRouter) run() {
	defer r.workers.Done()
	for {
		r.mu.Lock()
		for len(r.ready) == 0 && !r.closed {
			r.changed.Wait()
		}
		if len(r.ready) == 0 {
			if len(r.lanes) == 0 {
				r.finished = true
			}
			r.mu.Unlock()
			return
		}
		key := r.ready[0]
		r.ready = r.ready[1:]
		lane := r.lanes[key]
		item := lane.queue[0]
		lane.queue = lane.queue[1:]
		r.mu.Unlock()
		deferred := r.broker.routeRetainedEvent(item)
		r.mu.Lock()
		if deferred {
			at := 0
			for at < len(lane.queue) && lane.queue[at].replay {
				at++
			}
			lane.queue = append(lane.queue, retainedEvent{})
			copy(lane.queue[at+1:], lane.queue[at:])
			lane.queue[at] = item
		}
		if len(lane.queue) > 0 {
			r.ready = append(r.ready, key)
			r.changed.Signal()
		} else {
			delete(r.lanes, key)
		}
		r.mu.Unlock()
	}
}

func (r *brokerEventRouter) closeAndWait() {
	r.mu.Lock()
	r.closed = true
	r.changed.Broadcast()
	r.mu.Unlock()
	r.workers.Wait()
}

func (b *broker) routeRetainedEvent(item retainedEvent) bool {
	key := eventTurn(item.event)
	snapshot, err := b.lookupCurrentRetention(context.Background(), key) // returns locked
	if err == nil && !item.replay && b.replayGates[key.thread] > 0 {
		b.owner.mu.Unlock()
		return true
	}
	if err == nil {
		b.routeWithRetentionLocked(item.event, item.replay, snapshot)
	}
	if item.replay {
		b.replayGates[key.thread]--
		if b.replayGates[key.thread] <= 0 {
			delete(b.replayGates, key.thread)
		}
	}
	var publications []<-chan struct{}
	for identity, job := range b.retentionPending {
		if identity.thread == key.thread {
			publications = append(publications, job.done)
		}
	}
	b.owner.mu.Unlock()
	// Retain this accepted frame's budget until its exact identity publishes.
	// The ownership lock and other thread lanes remain available to Stop.
	for _, done := range publications {
		<-done
	}
	item.event.Release()
	return false
}

// Isolated ownership fixtures have no process router or disk history.
func (b *broker) routeLocked(event managedprocess.Event, replay bool) {
	key := eventTurn(event)
	b.routeWithRetentionLocked(event, replay, retentionSnapshot{closed: b.pendingTurnLocked(key)})
}
