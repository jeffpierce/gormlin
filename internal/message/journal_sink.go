package message

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/resultview"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// journalSink makes canonical delivery durable before the ordinary page sink
// sees it. BeginDispatch owns the accepted frame; this wrapper owns stream,
// result, and error frames for an admitted operation.
type journalSink struct {
	down    Sink
	journal seam.DispatchJournal
	cmd     seam.SendCommand
	op      *opState
}

func newJournalSink(down Sink, journal seam.DispatchJournal, cmd seam.SendCommand, op *opState) Sink {
	return &journalSink{down: down, journal: journal, cmd: cmd, op: op}
}

func (s *journalSink) Accepted(ev seam.Accepted) error {
	return s.persist(seam.SchemaAccepted, "accepted", ev.Envelope.CreatedAt, &ev,
		func(stored seam.ConversationFrame) error {
			ev.Envelope.Delivery = &stored.FrameCoordinate
			return s.down.Accepted(ev)
		})
}

func (s *journalSink) Emit(ev seam.StreamEvent) error {
	seq := ev.Sequence
	key := "stream:" + strconv.FormatInt(seq, 10)
	delivery := ev
	if ev.Delta != nil {
		content := *ev.Delta
		content.Blocks = append([]seam.ContentBlock(nil), ev.Delta.Blocks...)
		for i := range content.Blocks {
			if content.Blocks[i].Type == seam.ContentBlockImage && content.Blocks[i].ProviderPart != nil {
				content.Blocks[i].ProviderPart = nil // Opaque replay state belongs to canonical content, not the bounded stream frame.
			}
		}
		delivery.Delta = &content
	}
	return s.persist(seam.SchemaStreamEvent, key, ev.Envelope.CreatedAt, &delivery,
		func(stored seam.ConversationFrame) error {
			delivery.Envelope.Delivery = &stored.FrameCoordinate
			return s.down.Emit(delivery)
		})
}

// Result delivers the result the journal holds, not the one it was handed. A
// committed turn's frame is already stored as the bounded view of its saved
// line; a page that got the whole result here would keep every tool output of
// the turn, and hold a frame that differs from the one it reads back.
func (s *journalSink) Result(ev seam.Result) error {
	view, _ := resultview.Result(ev, resultview.Options{})
	return s.persist(seam.SchemaResult, "result", ev.Envelope.CreatedAt, &view,
		func(stored seam.ConversationFrame) error {
			var held seam.Result
			if err := json.Unmarshal(stored.Payload, &held); err != nil {
				return fmt.Errorf("message: decode stored result frame: %w", err)
			}
			held.Envelope.Delivery = &stored.FrameCoordinate
			return s.down.Result(held)
		})
}

func (s *journalSink) Error(ev seam.ErrorEvent) error {
	return s.persist(seam.SchemaErrorEvent, "error", ev.Envelope.CreatedAt, &ev,
		func(stored seam.ConversationFrame) error {
			ev.Envelope.Delivery = &stored.FrameCoordinate
			return s.down.Error(ev)
		})
}

func (s *journalSink) persist(schema, key string, created time.Time, event any, deliver func(seam.ConversationFrame) error) error {
	if created.IsZero() {
		created = time.Now().UTC()
	}
	// Delivery is assigned from the journal's authoritative append result. It
	// must not leak into the persisted payload if a caller reuses an event.
	switch e := event.(type) {
	case *seam.Accepted:
		e.Envelope.Delivery = nil
	case *seam.StreamEvent:
		e.Envelope.Delivery = nil
	case *seam.Result:
		e.Envelope.Delivery = nil
	case *seam.ErrorEvent:
		e.Envelope.Delivery = nil
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("message: marshal %s frame: %w", schema, err)
	}
	frame, err := s.journal.AppendFrame(context.Background(), seam.ConversationFrame{
		FrameCoordinate: seam.FrameCoordinate{ConversationID: s.cmd.ConversationID},
		OperationID:     s.op.operationID,
		SchemaVersion:   schema,
		EventKey:        key,
		Payload:         raw,
		CreatedAt:       created,
	})
	if err != nil {
		return err
	}
	if frame.FrameID == "" || frame.ConversationID == "" {
		return fmt.Errorf("message: %s frame returned no durable coordinate", key)
	}
	return deliver(frame)
}
