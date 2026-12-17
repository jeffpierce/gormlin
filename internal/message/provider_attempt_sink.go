package message

import "github.com/jeffpierce/gormlin/internal/seam"

// providerAttemptSink holds terminal and pre-output events until the authority
// knows whether this exact request attempt can be retried. Output releases the
// buffer and permanently closes the retry window for this attempt.
type providerAttemptSink struct {
	down     *offsetSink
	buffered []seam.StreamEvent
	// streamed is its own value because the attempt's context reads it, and a
	// tool call's context, made from that one, can be kept after the turn:
	// holding the sink there would hold the turn and its whole history.
	streamed     *bool
	hiddenOutput bool
	// startedDelivered is shared by every attempt of one operation so
	// message.started reaches the UI once, however many retries run.
	startedDelivered *bool
}

func (s *providerAttemptSink) Emit(ev seam.StreamEvent) error {
	if *s.streamed {
		if ev.EventType.Terminal() {
			s.buffered = append(s.buffered, ev)
			return nil
		}
		return s.emitDown(ev)
	}
	if providerAttemptOutput(ev) {
		for _, pending := range s.buffered {
			if err := s.emitDown(pending); err != nil {
				return err
			}
		}
		s.buffered = nil
		*s.streamed = true
		return s.emitDown(ev)
	}
	s.buffered = append(s.buffered, ev)
	return nil
}

func providerAttemptOutput(ev seam.StreamEvent) bool {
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

func (s *providerAttemptSink) releaseForRetry() error {
	for _, ev := range s.buffered {
		if ev.EventType == seam.StreamMessageStarted {
			if err := s.emitDown(ev); err != nil {
				return err
			}
		}
	}
	s.buffered = nil
	return nil
}

func (s *providerAttemptSink) finish(card *providerRetryCard, cardText string) error {
	if card == nil || !card.open {
		for _, ev := range s.buffered {
			if err := s.emitDown(ev); err != nil {
				return err
			}
		}
		s.buffered = nil
		return nil
	}
	if s.hiddenOutput {
		if err := card.close(cardText); err != nil {
			return err
		}
		for _, ev := range s.buffered {
			if err := s.emitDown(ev); err != nil {
				return err
			}
		}
		s.buffered = nil
		return nil
	}
	if *s.streamed {
		if len(s.buffered) == 0 {
			return card.close(cardText)
		}
		if err := card.closeInsideAttempt(s.down, s.buffered[0].Sequence, cardText); err != nil {
			return err
		}
		for _, ev := range s.buffered {
			if err := s.emitDown(ev); err != nil {
				return err
			}
		}
		s.buffered = nil
		return nil
	}
	localNext := int64(0)
	hasNext := false
	terminalIndex := len(s.buffered)
	for i, ev := range s.buffered {
		if ev.EventType.Terminal() {
			terminalIndex = i
			localNext, hasNext = ev.Sequence, true
			break
		}
		if ev.Sequence >= localNext {
			localNext, hasNext = ev.Sequence+1, true
		}
		if err := s.emitDown(ev); err != nil {
			return err
		}
	}
	if !hasNext {
		localNext = 0
	}
	if err := card.closeInsideAttempt(s.down, localNext, cardText); err != nil {
		return err
	}
	for _, ev := range s.buffered[terminalIndex:] {
		if err := s.emitDown(ev); err != nil {
			return err
		}
	}
	s.buffered = nil
	return nil
}

// emitDown delivers one event, dropping a repeated message.started: a failed
// attempt that already announced the message (Gemini emits it on a rejected
// response) must not make the retry announce it a second time.
func (s *providerAttemptSink) emitDown(ev seam.StreamEvent) error {
	if ev.EventType == seam.StreamMessageStarted && s.startedDelivered != nil {
		if *s.startedDelivered {
			return nil
		}
		*s.startedDelivered = true
	}
	return s.down.Emit(ev)
}
