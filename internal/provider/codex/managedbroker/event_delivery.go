package managedbroker

import "github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"

func (b *broker) drainProcessEvents() {
	for {
		select {
		case event, ok := <-b.process.Notifications():
			if !ok {
				return
			}
			b.eventRouter.enqueue(event, false)
		default:
			return
		}
	}
}

func (b *broker) flushEarlyLocked() {
	early := b.early
	b.early = nil
	for _, event := range early {
		if b.eventRouter == nil {
			b.routeLocked(event, true)
			event.Release()
			continue
		}
		if b.replayGates == nil {
			b.replayGates = make(map[string]int)
		}
		b.replayGates[eventTurn(event).thread]++
		if !b.eventRouter.enqueue(event, true) {
			b.replayGates[eventTurn(event).thread]--
			b.lateFailureLocked(nil, "early_event_after_reader_drain")
		}
	}
}

func (b *broker) discardEarlyLocked() {
	for _, event := range b.early {
		event.Release()
	}
	b.early = nil
}

func (b *broker) deliverLocked(p *Participant, event managedprocess.Event) {
	if p.failure != nil || p.closing {
		b.rejectLocked(event, "participant_unavailable")
		event.Release()
		return
	}
	if event.Reply != nil {
		wrapped, ok := b.reserveCallbackLocked(p, event.Reply)
		if !ok {
			b.rejectLocked(event, "callback_quota_exceeded")
			event.Release()
			b.record(p, "callback_refused", "quota")
			return
		}
		event.Reply = wrapped
	}
	select {
	case p.events <- event:
	default:
		b.rejectLocked(event, "participant_queue_overflow")
		event.Release()
		p.failLocked(failure("participant_queue_overflow"))
		b.fences[p.thread] = true
	}
}
