package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/actionlog"
)

// frameBook is the one in-process store of conversation frames: the dispatch
// stream, terminal results, work and child frames alike. Each conversation has
// one sequence; each (operation, event key) names at most one frame. Frames end
// at exit; what outlives them is the transcript file.
type frameBook struct {
	mu    sync.Mutex
	byID  map[string][]seam.ConversationFrame // by conversation, in sequence order
	byKey map[workFrameKey]seam.ConversationFrame
	// last is the newest sequence each conversation was given. It outlives the
	// frames: a released frame can be the newest one, and its sequence is never
	// given to another.
	last map[string]int64
}

var frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}, last: map[string]int64{}}

// storeJournalFrame assigns the next conversation sequence to a frame and keeps
// it. One frame per (operation, event key): a second one is the same event
// again and returns the stored frame. Keeping both would show the event twice
// (byID) while byKey kept only the second.
func storeJournalFrame(frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	return storeJournalFrameContext(context.Background(), frame)
}

func storeJournalFrameContext(ctx context.Context, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	frameStore.mu.Lock()
	key := workFrameKey{frame.OperationID, frame.EventKey}
	if existing, stored := frameStore.byKey[key]; stored {
		frameStore.mu.Unlock()
		return existing, nil
	}
	conv := string(frame.ConversationID)
	if frameStore.last == nil {
		frameStore.last = map[string]int64{}
	}
	frameStore.last[conv]++
	frame.ConversationSequence = frameStore.last[conv]
	if frame.FrameID == "" {
		frame.FrameID = seam.NewOpaqueID()
	}
	if frame.CreatedAt.IsZero() {
		frame.CreatedAt = time.Now().UTC()
	}
	frameStore.byID[conv] = append(frameStore.byID[conv], frame)
	frameStore.byKey[key] = frame
	released, releasedBytes, kept, heldTotal := 0, 0, 0, 0
	if frame.SchemaVersion == seam.SchemaResult {
		released, releasedBytes = releaseStreamFramesLocked(conv, frame.OperationID)
		kept, heldTotal = len(frameStore.byID[conv]), len(frameStore.byKey)
	}
	frameStore.mu.Unlock()
	slog.Debug("frame stored", "module", "conversation", "operation_id", frame.OperationID, "event_key", frame.EventKey,
		"conversation_id", frame.ConversationID, "sequence", frame.ConversationSequence, "schema", frame.SchemaVersion)
	if released > 0 {
		slog.Debug("frames released", "module", "conversation", "operation_id", frame.OperationID,
			"conversation_id", frame.ConversationID, "released", released, "released_bytes", releasedBytes,
			"kept", kept, "held_total", heldTotal, "cause", "result_stored")
	}
	recordActionFrame(frame)
	notifyStateContext(ctx, seam.StateTopicConversationFrames, conv, frame.ConversationSequence)
	notifyActivityContext(ctx, conv)
	if frame.SchemaVersion != seam.SchemaStreamEvent {
		// A lifecycle frame (accepted, result) can be a child's new outcome source.
		signalWork(WorkChangeTurn)
	}
	return frame, nil
}

// releaseStreamFramesLocked drops one operation's stream frames once its result
// is stored. Nothing reads them after the result: transcript hydration skips
// them for a closed operation or one with a committed pair, the UI and Discord
// render the result payload, and the join readers answer for a tool call the
// operation is making right now. Every other frame stays: accepted, result,
// error, inbox and work frames are small and other readers need them.
//
// The kept frames go into a NEW slice. snapshotJournalFrames hands the live
// slice to a transcript read, so the old backing array must never be rewritten
// in place. It is as long as what it keeps: one sized for the frames before the
// release held 418 MB of empty slots in a day's run.
//
// Called with frameStore.mu held.
func releaseStreamFramesLocked(conv string, operationID seam.OpaqueID) (released, releasedBytes int) {
	list := frameStore.byID[conv]
	streamed := func(f seam.ConversationFrame) bool {
		return f.OperationID == operationID && f.SchemaVersion == seam.SchemaStreamEvent
	}
	for _, f := range list {
		if streamed(f) {
			delete(frameStore.byKey, workFrameKey{f.OperationID, f.EventKey})
			released++
			releasedBytes += len(f.Payload)
		}
	}
	if released == 0 {
		return 0, 0
	}
	kept := make([]seam.ConversationFrame, 0, len(list)-released)
	for _, f := range list {
		if !streamed(f) {
			kept = append(kept, f)
		}
	}
	frameStore.byID[conv] = kept
	return released, releasedBytes
}

// releaseSettledStream drops the stream frames of an operation that is over.
// Its result frame has released them already; this is for an operation whose
// result frame could not be stored, which kept every frame until exit.
func releaseSettledStream(conversationID string, operationID seam.OpaqueID) {
	frameStore.mu.Lock()
	released, releasedBytes := releaseStreamFramesLocked(conversationID, operationID)
	heldTotal := len(frameStore.byKey)
	frameStore.mu.Unlock()
	if released > 0 {
		slog.Warn("frames released without a result frame", "module", "conversation", "operation_id", operationID,
			"conversation_id", conversationID, "released", released, "released_bytes", releasedBytes, "held_total", heldTotal,
			"cause", "operation_settled", "effect", "an open chat shows this turn's result when it next loads the conversation")
	}
}

// journalFrameFor returns the frame an (operation, event key) names.
func journalFrameFor(operationID seam.OpaqueID, eventKey string) (seam.ConversationFrame, bool) {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	f, ok := frameStore.byKey[workFrameKey{operationID, eventKey}]
	return f, ok
}

// journalFramesAfter returns a conversation's frames past a sequence.
func journalFramesAfter(conversationID string, after int64) []seam.ConversationFrame {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	var out []seam.ConversationFrame
	for _, f := range frameStore.byID[conversationID] {
		if f.ConversationSequence > after {
			out = append(out, f)
		}
	}
	return out
}

// snapshotJournalFrames captures the immutable prefix that existed before a
// transcript read. Appends add to the slice beyond the captured length.
func snapshotJournalFrames(conversationID string) ([]seam.ConversationFrame, int64) {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	return frameStore.byID[conversationID], frameStore.last[conversationID]
}

// journalLatestSequence is the conversation's newest frame sequence (0: none).
func journalLatestSequence(conversationID string) int64 {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	return frameStore.last[conversationID]
}

// operationFrames returns one operation's frames of a schema, in sequence order.
func operationFrames(operationID seam.OpaqueID, schema string) []seam.ConversationFrame {
	frameStore.mu.Lock()
	var out []seam.ConversationFrame
	for key, f := range frameStore.byKey {
		if key.operation == operationID && f.SchemaVersion == schema {
			out = append(out, f)
		}
	}
	frameStore.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ConversationSequence < out[j].ConversationSequence })
	return out
}

// operationStreamHead is the newest stream-event sequence of an operation (0:
// none yet). Working turns capture it as their stream coverage.
func operationStreamHead(operationID seam.OpaqueID) int64 {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	var head int64
	for key, f := range frameStore.byKey {
		if key.operation == operationID && f.SchemaVersion == seam.SchemaStreamEvent && f.ConversationSequence > head {
			head = f.ConversationSequence
		}
	}
	return head
}

// frameCount is the number of frames the process holds.
func frameCount() int64 {
	frameStore.mu.Lock()
	defer frameStore.mu.Unlock()
	return int64(len(frameStore.byKey))
}

// recordActionFrame feeds the recent-actions recorder: tool start/completion
// stream frames, and the outcome of the operation's terminal result.
func recordActionFrame(frame seam.ConversationFrame) {
	switch {
	case frame.SchemaVersion == seam.SchemaStreamEvent:
		var head struct {
			EventType seam.StreamEventType `json:"event_type"`
		}
		if json.Unmarshal(frame.Payload, &head) != nil ||
			(head.EventType != seam.StreamToolStarted && head.EventType != seam.StreamToolCompleted) {
			return
		}
		var event seam.StreamEvent
		if err := json.Unmarshal(frame.Payload, &event); err != nil {
			slog.Warn("action frame unreadable", "effect", "the action log omits this tool event", "module", "conversation", "operation_id", frame.OperationID,
				"conversation_id", frame.ConversationID, "sequence", frame.ConversationSequence, "cause", err.Error())
			return
		}
		actionlog.Default.Record(string(frame.ConversationID), string(frame.OperationID), event)
	case frame.EventKey == "result" && frame.SchemaVersion == seam.SchemaResult:
		var result struct {
			Outcome seam.Outcome `json:"outcome"`
		}
		if err := json.Unmarshal(frame.Payload, &result); err != nil || result.Outcome == "" {
			slog.Warn("action frame outcome unreadable", "effect", "the action log does not record this operation's outcome", "module", "conversation", "operation_id", frame.OperationID,
				"conversation_id", frame.ConversationID, "sequence", frame.ConversationSequence)
			return
		}
		actionlog.Default.EndOperation(string(frame.OperationID), string(result.Outcome))
	}
}
