package managedbroker

import (
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

// queueLocked hands an event to the participant's consumer in arrival order.
// A consumer that is behind is ordinary: events it has not taken yet wait in
// the backlog and are fed to it as it reads, and the turn continues. Each
// waiting event keeps its lease on the process's byte budget, which is the
// bound on the memory a stalled consumer can hold.
func (p *Participant) queueLocked(event managedprocess.Event) {
	if !p.draining {
		select {
		case p.events <- event:
			return
		default:
		}
		p.draining = true
		p.broker.record(p, "participant_backlog_started", "none", "queue_capacity", cap(p.events))
		go p.drainBacklog()
	}
	p.backlog = append(p.backlog, event)
}

// drainBacklog feeds waiting events to the consumer without holding the
// ownership lock while it waits. It ends when the backlog is empty or the
// participant has finished.
func (p *Participant) drainBacklog() {
	mu := &p.broker.owner.mu
	delivered := 0
	for {
		mu.Lock()
		if len(p.backlog) == 0 || p.doneClosed {
			p.releaseBacklogLocked()
			p.draining = false
			p.broker.record(p, "participant_backlog_drained", "none", "delivered", delivered)
			mu.Unlock()
			return
		}
		event := p.backlog[0]
		p.backlog[0] = managedprocess.Event{}
		p.backlog = p.backlog[1:]
		mu.Unlock()
		select {
		case p.events <- event:
			delivered++
		case <-p.done:
			mu.Lock()
			p.settleUndeliveredLocked(event)
			mu.Unlock()
		}
	}
}

// releaseBacklogLocked settles every event still waiting when the participant
// finishes, keeping late usage for the attempt's accounting.
func (p *Participant) releaseBacklogLocked() {
	for _, event := range p.backlog {
		p.settleUndeliveredLocked(event)
	}
	p.backlog = nil
}

func (p *Participant) settleUndeliveredLocked(event managedprocess.Event) {
	if p.late != nil && !event.Request && event.Method == appserver.NotifTokenUsage {
		p.broker.enqueueLateUsageLocked(p.late, event)
	}
	event.Release()
}
