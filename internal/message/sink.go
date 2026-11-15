package message

import (
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sequencedSink is the "sink wrapper that stamps operation identity and
// enforces sequence monotonicity" required between an adapter
// and the caller's Sink. It is the only thing a seam.ProviderAdapter is
// handed as a seam.StreamSink (ports.go:64); the adapter supplies event_type,
// delta, provider_item_id, terminal, and the sequence number it believes is
// next, and this wrapper supplies every envelope/causal field the adapter has
// no business setting itself.
//
// Ownership: mu guards expectedSeq, last and accumulated content, because
// an adapter's Dispatch may itself fan work across goroutines while it
// streams (seam.ProviderAdapter makes no threading promise either way).
type sequencedSink struct {
	mu             sync.Mutex
	down           Sink
	op             *opState
	cmd            seam.SendCommand
	configRevision seam.ConfigRevision
	streamID       seam.OpaqueID
	expectedSeq    int64
	last           *int64
	// acc accumulates the assistant content observed on this stream in event
	// order: content.delta and reasoning.delta coalesce into a trailing block
	// of their kind. Native provider-executed tool blocks are retained here.
	// Ordinary host tool blocks belong to toolloop.go; dispatch.go interleaves
	// those between drained text runs at each redispatch boundary. Owned by
	// sequencedSink, guarded by mu like every other mutable field, because an
	// adapter may emit from more than one goroutine.
	acc []seam.ContentBlock
	// streamedBytes counts the text and tool-argument bytes the adapter has
	// streamed on this stream (guarded by mu), for a compaction card.
	streamedBytes int64
	// seqMu serializes sequence assignment of visible adapter events with host
	// status events (a compaction card ticking while the model streams);
	// hostInserted counts those host events so adapter events shift past them.
	seqMu        sync.Mutex
	hostInserted int64
}

func newSequencedSink(down Sink, cfgRev seam.ConfigRevision, op *opState, cmd seam.SendCommand, streamID seam.OpaqueID) *sequencedSink {
	return &sequencedSink{down: down, op: op, cmd: cmd, configRevision: cfgRev, streamID: streamID}
}

// Emit implements seam.StreamSink. It refuses a non-monotonic sequence
// outright rather than silently renumbering it, because a renumbered
// sequence would let a caller believe it saw every event when the adapter's
// own accounting disagreed.
func (s *sequencedSink) Emit(ev seam.StreamEvent) error {
	return s.emitPrepared(s.stamp(ev))
}

// emitPrepared retains the exact envelope used by producer frame sizing.
func (s *sequencedSink) emitPrepared(ev seam.StreamEvent) error {
	s.mu.Lock()
	if ev.Sequence != s.expectedSeq {
		want := s.expectedSeq
		s.mu.Unlock()
		return asHostSink(fmt.Errorf("message: stream sequence out of order for operation %s: got %d want %d",
			s.op.operationID, ev.Sequence, want))
	}
	s.expectedSeq++
	seq := ev.Sequence
	s.last = &seq
	s.streamedBytes += streamedEventBytes(ev)
	switch ev.EventType {
	case seam.StreamContentDelta:
		s.accumulateLocked(seam.ContentBlockText, ev.Delta, providerItemID(ev.ProviderItemID), providerPhase(ev.ProviderPhase))
	case seam.StreamReasoningDelta:
		s.accumulateLocked(seam.ContentBlockReasoning, ev.Delta, providerItemID(ev.ProviderItemID), "")
	case seam.StreamToolStarted, seam.StreamToolCompleted:
		if s.op.binding.ExecutionMode == seam.ExecutionModeNativeAgent && ev.Delta != nil {
			for _, block := range ev.Delta.Blocks {
				if (ev.EventType == seam.StreamToolStarted && block.ToolCall != nil) ||
					(ev.EventType == seam.StreamToolCompleted && block.ToolResult != nil) {
					s.acc = append(s.acc, block)
				}
			}
		}
	}
	s.mu.Unlock()

	return asHostSink(s.down.Emit(ev))
}

func (s *sequencedSink) stamp(ev seam.StreamEvent) seam.StreamEvent {
	seq := ev.Sequence
	ev.SchemaVersion = seam.SchemaStreamEvent
	ev.OperationID = s.op.operationID
	ev.TraceID = s.op.traceID
	ev.CreatedAt = time.Now().UTC()
	ev.ConfigRevision = s.configRevision
	ev.Actor = seam.ActorStandingAgent
	ev.Redaction = seam.StandardRedaction()
	ev.StreamID = s.streamID
	ev.Causal = seam.Causal{
		CausalID:           seam.NewOpaqueID(),
		ParentOperationID:  workParentOperation(s.cmd),
		CommandID:          s.cmd.CommandID,
		StreamID:           &s.streamID,
		Sequence:           &seq,
		ConversationID:     s.cmd.ConversationID,
		ConversationHeadID: s.cmd.ConversationHeadID,
		MessageID:          s.cmd.MessageID,
		MessageGeneration:  s.cmd.MessageGeneration,
		EmittedBy:          string(seam.ModuleMessage),
	}

	return ev
}

func providerItemID(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

func providerPhase(phase *string) string {
	if phase == nil {
		return ""
	}
	switch *phase {
	case "commentary", "partial_answer", "final_answer":
		return *phase
	default:
		return ""
	}
}

// lastSequence returns the highest sequence accepted so far, or nil if none
// was ever emitted.
func (s *sequencedSink) lastSequence() *int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// accumulateLocked folds one delta's text into the trailing accumulated block
// of blockType, starting a new block on a kind change. Callers hold s.mu.
func (s *sequencedSink) accumulateLocked(blockType seam.ContentBlockType, delta *seam.Content, itemID, phase string) {
	if delta != nil {
		for _, b := range delta.Blocks {
			// A model-produced image (or its named failure) is its own block
			// in stream order; bytes never ride a stream event.
			if b.Type == seam.ContentBlockImage && blockType == seam.ContentBlockText && b.Generated != nil {
				b.Data = nil
				s.acc = append(s.acc, b)
				continue
			}
			if b.Text == "" {
				continue
			}
			blockItemID := itemID
			if blockItemID == "" {
				blockItemID = b.ProviderItemID
			}
			if n := len(s.acc); n > 0 && s.acc[n-1].Type == blockType && s.acc[n-1].ProviderItemID == blockItemID {
				s.acc[n-1].Text += b.Text
				continue
			}
			s.acc = append(s.acc, seam.ContentBlock{Type: blockType, Text: b.Text, ProviderItemID: blockItemID, ProviderPhase: phase})
		}
	}
	if phase != "" && itemID != "" {
		for i := len(s.acc) - 1; i >= 0; i-- {
			if s.acc[i].Type == blockType && s.acc[i].ProviderItemID == itemID {
				s.acc[i].ProviderPhase = phase
			}
		}
	}
}

// drainContent returns the blocks accumulated since the previous drain and
// resets the accumulator. dispatch.go calls it at each tool-loop redispatch
// boundary and once after the terminal event, so the ONE committed assistant
// row carries every streamed text run in order, interleaved with the loop's
// tool_call/tool_result parts.
func (s *sequencedSink) drainContent() []seam.ContentBlock {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.acc
	s.acc = nil
	return out
}

func streamedEventBytes(ev seam.StreamEvent) int64 {
	var n int64
	if ev.ToolEvent != nil && ev.ToolEvent.Status {
		return 0
	}
	if ev.Delta != nil {
		for _, block := range ev.Delta.Blocks {
			n += int64(len(block.Text))
		}
	}
	if ev.ToolEvent != nil {
		n += int64(len(ev.ToolEvent.Arguments))
	}
	return n
}

func (s *sequencedSink) streamedSoFar() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streamedBytes
}
