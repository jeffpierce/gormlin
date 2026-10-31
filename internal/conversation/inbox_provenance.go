package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// provenanceLocked derives an inbox item's provenance from the wake that
// admitted it, never from content or caller-supplied labels. f.mu is held.
func (f *flightMemory) provenanceLocked(itemID seam.OpaqueID) *seam.TranscriptProvenance {
	w := f.wakes[itemID]
	if w == nil {
		return nil
	}
	producer := w.admission.Producer
	if !validProducerIdentity(producer) {
		return nil
	}
	kind := seam.TranscriptSourceAutomated
	if producer.Kind == "heartbeat.occurrence" {
		kind = seam.TranscriptSourceHeartbeat
	}
	return &seam.TranscriptProvenance{Kind: kind, ProducerKind: producer.Kind,
		ProducerResourceID: producer.ResourceID, WorkOriginID: itemID, StandingAgentID: producer.StandingAgentID, ConversationID: producer.ConversationID}
}
