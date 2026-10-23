package message

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// firstEventLogSink records the first operator-visible stream or terminal
// delivery after it reached the real downstream sink. It never logs content.
type firstEventLogSink struct {
	down         Sink
	log          *slog.Logger
	op           *opState
	once         sync.Once
	acceptedOnce sync.Once
	acceptedMu   sync.Mutex
	acceptedAt   time.Time
}

func (s *firstEventLogSink) Accepted(ev seam.Accepted) error {
	if err := s.down.Accepted(ev); err != nil {
		return err
	}
	s.acceptedOnce.Do(func() {
		s.acceptedMu.Lock()
		s.acceptedAt = time.Now()
		s.acceptedMu.Unlock()
	})
	return nil
}

func (s *firstEventLogSink) Emit(ev seam.StreamEvent) error {
	if err := s.down.Emit(ev); err != nil {
		return err
	}
	if visibleStreamEvent(ev) {
		s.record(string(ev.EventType))
	}
	return nil
}

func (s *firstEventLogSink) Result(ev seam.Result) error {
	if err := s.down.Result(ev); err != nil {
		return err
	}
	s.record("message.result")
	return nil
}

func (s *firstEventLogSink) Error(ev seam.ErrorEvent) error {
	if err := s.down.Error(ev); err != nil {
		return err
	}
	s.record("message.error")
	return nil
}

func visibleStreamEvent(ev seam.StreamEvent) bool {
	if ev.ToolEvent != nil && ev.ToolEvent.Status {
		return false
	}
	switch ev.EventType {
	case seam.StreamContentDelta, seam.StreamReasoningDelta, seam.StreamToolStarted,
		seam.StreamToolProgress, seam.StreamToolCompleted:
		return true
	default:
		return false
	}
}

func (s *firstEventLogSink) record(eventType string) {
	s.once.Do(func() {
		s.acceptedMu.Lock()
		acceptedAt := s.acceptedAt
		s.acceptedMu.Unlock()
		if acceptedAt.IsZero() {
			acceptedAt = s.op.acceptedAt
		}
		s.log.Info("message.first_event.delivered", "receipt", true, "conversation_id", s.op.conversationID,
			"event_type", eventType, "ms_since_accept", time.Since(acceptedAt).Milliseconds())
	})
}
