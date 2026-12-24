package conversation

import (
	"sync"
	"sync/atomic"
)

// WorkChange names what moved in the state the work loops act on (the enrolled-work executor and the DAG
// executor). Those loops run a pass when one of these is reported and are otherwise blocked; nothing re-reads
// this state on a clock.
type WorkChange string

const (
	// WorkChangeEnrollment: a child origin was enrolled for execution.
	WorkChangeEnrollment WorkChange = "enrollment"
	// WorkChangeDecision: an admission decision of enrolled work was recorded.
	WorkChangeDecision WorkChange = "decision"
	// WorkChangeInvocation: an admitted invocation was added to an origin's chain.
	WorkChangeInvocation WorkChange = "invocation"
	// WorkChangeStop: an operator stop or a pre-admission child stop was recorded.
	WorkChangeStop WorkChange = "stop"
	// WorkChangeCapture: a child result was captured (a new one, never a replay of a saved one).
	WorkChangeCapture WorkChange = "capture"
	// WorkChangeTurn: an operation's lifecycle frame (accepted, result, receipt) was stored. Stream deltas are
	// not lifecycle frames and never report.
	WorkChangeTurn WorkChange = "turn"
	// WorkChangeInbox: a conversation's inbox list changed (an item queued, claimed, finished or moved).
	WorkChangeInbox WorkChange = "inbox"
	// WorkChangeRollover: a context rollover settled, so work may continue in its successor.
	WorkChangeRollover WorkChange = "rollover"
	// WorkChangeUnarchive: a conversation came back from the archive, so work parked on it may resume.
	WorkChangeUnarchive WorkChange = "unarchive"
	// WorkChangeTaskTurn: an open Jobs task may start its next turn now. Only the enrolled-work executor acts on it.
	WorkChangeTaskTurn WorkChange = "task_turn"
	// WorkChangeMain: an agent that had no Main got one. Only the DAG executor acts on it.
	WorkChangeMain WorkChange = "main"
)

// workObservers is copy-on-write so a report never takes a lock a writer may already hold.
var workObservers struct {
	mu   sync.Mutex
	next int
	list atomic.Pointer[[]workObserver]
}

type workObserver struct {
	id int
	fn func(WorkChange)
}

// ObserveWorkChanges registers fn to be told, once the change is visible to readers, that the work state moved.
// The work state is process state shared by every Store, so the observers are too. fn runs on the writer's
// goroutine, possibly under the writer's locks: it must only record the change and return (a non-blocking
// send on a buffered channel). The returned stop removes it.
func (s *Store) ObserveWorkChanges(fn func(WorkChange)) (stop func()) {
	if fn == nil {
		return func() {}
	}
	workObservers.mu.Lock()
	workObservers.next++
	id := workObservers.next
	var current []workObserver
	if p := workObservers.list.Load(); p != nil {
		current = *p
	}
	next := append(append(make([]workObserver, 0, len(current)+1), current...), workObserver{id: id, fn: fn})
	workObservers.list.Store(&next)
	workObservers.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			workObservers.mu.Lock()
			defer workObservers.mu.Unlock()
			var current []workObserver
			if p := workObservers.list.Load(); p != nil {
				current = *p
			}
			kept := make([]workObserver, 0, len(current))
			for _, o := range current {
				if o.id != id {
					kept = append(kept, o)
				}
			}
			workObservers.list.Store(&kept)
		})
	}
}

// signalWork reports a change; call it after the change is visible to readers.
func signalWork(change WorkChange) {
	p := workObservers.list.Load()
	if p == nil {
		return
	}
	for _, o := range *p {
		o.fn(change)
	}
}
