package dagcontrol

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
)

// goalFileKind is the jobs-home kind of a goal file (goals.KindGoal; not imported to keep this package clear of goals).
const goalFileKind = "goal"

// subscribe connects the service to the producers of the changes its passes act on. Every callback only
// records the change and wakes a loop; the passes run on the service's own goroutines.
func (s *Service) subscribe() {
	if s.cfg.Conversations != nil {
		s.unsubscribe = append(s.unsubscribe, s.cfg.Conversations.ObserveWorkChanges(func(change conversation.WorkChange) {
			switch change {
			case conversation.WorkChangeTaskTurn:
				// This service reports it for the work executor; it owes a pass nothing.
			case conversation.WorkChangeInbox:
				if s.mergeWakeOwed.Load() {
					s.signal(string(change), true)
				}
			case conversation.WorkChangeMain:
				s.mainAppeared.Store(true)
				s.signal(string(change), true)
			case conversation.WorkChangeUnarchive:
				s.releaseAndSignal(string(change))
				s.signalEvidence()
			case conversation.WorkChangeTurn, conversation.WorkChangeCapture:
				s.signal(string(change), true)
				s.signalEvidence() // a worker's transcript or result moved
			default:
				s.signal(string(change), true)
			}
		}))
	}
	if s.cfg.RunChanges != nil {
		// Runs and their holds are job files of kind "dag"; "" is a move or delete whose kind is not known.
		s.unsubscribe = append(s.unsubscribe, s.cfg.RunChanges(func(kind string) {
			if kind == goalFileKind {
				// A goal write can release a task or let its owed merge wake reach its owner.
				if s.goalHeld.Load() || s.mergeWakeOwed.Load() {
					s.signal("goal_written", true)
				}
				return
			}
			if kind != "dag" && kind != "" {
				return
			}
			s.signal("run_written", true)
			s.signalEvidence()
			s.waiters.wake()
		}))
	}
	if s.cfg.SubscribeConfig != nil {
		s.unsubscribe = append(s.unsubscribe, s.cfg.SubscribeConfig(func(config.Snapshot) {
			s.releaseAndSignal("configuration")
		}))
	}
}

// signalEvidence wakes the run evidence refresh with a non-blocking send.
func (s *Service) signalEvidence() {
	if s.evidenceWake == nil {
		return
	}
	select {
	case s.evidenceWake <- struct{}{}:
	default:
	}
}
