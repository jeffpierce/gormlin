package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Read actual host-owned origin columns, not Content or caller-supplied source
// labels. All inbox scanners share this correlated same-principal identity.
const inboxProvenanceColumn = `COALESCE((SELECT json_object(
 'work_origin_id',w.work_origin_id,'operation_id',w.operation_id,'origin_kind',w.origin_kind,
 'producer_key',w.producer_key,'kind',w.producer_kind,'resource_id',w.resource_id,
 'principal_id',w.principal_id,'standing_agent_id',w.standing_agent_id,'conversation_id',w.producer_conversation_id)
 FROM work_origins w WHERE w.work_origin_id=conversation_inbox.item_id AND w.principal_id=conversation_inbox.principal_id),'')`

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
