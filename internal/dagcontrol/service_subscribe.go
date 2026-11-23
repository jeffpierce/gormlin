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
			case conversation.WorkChangeInbox:
				// A run's state never reads a conversation inbox.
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
				// A goal file was written (a Resume, a Block, usage). It matters only while a task waits
				// for its goal: then a pass releases the task if the goal now allows it.
				if s.goalHeld.Load() {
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
