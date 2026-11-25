package bridge

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// meterSources remembers, per conversation, where the Chat meter's last
// reading came from, so the change is logged once at INFO instead of on every
// meter read. Bounded: cleared when it reaches meterSourceLimit conversations.
var meterSources = struct {
	sync.Mutex
	last map[seam.OpaqueID]string
}{last: map[seam.OpaqueID]string{}}

const meterSourceLimit = 4096

// noteMeterSource logs "context meter source changed" when the reading's
// source (provider count, local estimate, none) differs from the last one this
// process served for the conversation, e.g. provider -> local estimate right
// after a compaction and back once the next request is counted.
func noteMeterSource(deps Deps, m seam.ContextWindowMeasurement) {
	if deps.Log == nil || m.ConversationID == "" {
		return
	}
	// No figure shown means no source, whatever count the reading was built from.
	source := "none"
	if m.HasUsage() && m.MeasurementSource != "" {
		source = string(m.MeasurementSource)
	}
	meterSources.Lock()
	previous, seen := meterSources.last[m.ConversationID]
	if !seen && len(meterSources.last) >= meterSourceLimit {
		meterSources.last = map[seam.OpaqueID]string{}
	}
	meterSources.last[m.ConversationID] = source
	meterSources.Unlock()
	if seen && previous == source {
		return
	}
	if !seen {
		previous = "unread"
	}
	deps.Log.Info("context meter source changed", "module", "bridge", "conversation_id", m.ConversationID,
		"from", previous, "to", source, "status", m.Status, "reason", m.Reason,
		"usage_attempt_id", m.AttemptID, "input_tokens", tokenCount(m.InputTokens), "model_id", m.ModelID)
}
