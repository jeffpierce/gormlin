package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transitional wave B: the correlated-subquery column another leaf's
// transcript_inbox.go still selects. Wave C deletes it with that caller.
const inboxProvenanceColumn = `COALESCE((SELECT json_object(
 'work_origin_id',w.work_origin_id,'operation_id',w.operation_id,'origin_kind',w.origin_kind,
 'producer_key',w.producer_key,'kind',w.producer_kind,'resource_id',w.resource_id,
 'principal_id',w.principal_id,'standing_agent_id',w.standing_agent_id,'conversation_id',w.producer_conversation_id)
 FROM work_origins w WHERE w.work_origin_id=conversation_inbox.item_id AND w.principal_id=conversation_inbox.principal_id),'')`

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
	return &seam.TranscriptProvenance{Kind: kind, PrincipalID: producer.PrincipalID, ProducerKind: producer.Kind,
		ProducerResourceID: producer.ResourceID, WorkOriginID: itemID, StandingAgentID: producer.StandingAgentID, ConversationID: producer.ConversationID}
}

// inboxProvenance decodes the SQL provenance column of the transitional row
// shape (inbox_sqlcompat.go).
func inboxProvenance(raw string, itemID seam.OpaqueID) *seam.TranscriptProvenance {
	var source struct {
		seam.WorkProducerIdentity
		OriginID    seam.OpaqueID `json:"work_origin_id"`
		OperationID seam.OpaqueID `json:"operation_id"`
		OriginKind  string        `json:"origin_kind"`
		ProducerKey string        `json:"producer_key"`
	}
	if raw == "" || len(raw) > 8192 || json.Unmarshal([]byte(raw), &source) != nil ||
		source.OriginID != itemID || source.OperationID == "" || source.OriginKind != "wake" || !validProducerIdentity(source.WorkProducerIdentity) {
		return nil
	}
	key, err := producerKey(source.WorkProducerIdentity)
	if err != nil || key != source.ProducerKey {
		return nil
	}
	kind := seam.TranscriptSourceAutomated
	if source.Kind == "heartbeat.occurrence" {
		kind = seam.TranscriptSourceHeartbeat
	}
	return &seam.TranscriptProvenance{Kind: kind, PrincipalID: source.PrincipalID, ProducerKind: source.Kind,
		ProducerResourceID: source.ResourceID, WorkOriginID: source.OriginID, StandingAgentID: source.StandingAgentID, ConversationID: source.ConversationID}
}
