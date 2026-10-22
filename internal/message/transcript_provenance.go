package message

import "github.com/jeffpierce/gormlin/internal/seam"

// acceptedProvenance is the live-frame projection of trusted ingress. Durable
// hydration repeats the stronger work-origin join inside conversation.Store.
func acceptedProvenance(cmd seam.SendCommand) *seam.TranscriptProvenance {
	origin := cmd.Origin
	if origin == nil {
		return nil
	}
	if origin.InboxOperator != nil && !*origin.InboxOperator {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown, PrincipalID: origin.Endpoint.PrincipalID}
	}
	if origin.Kind == "local-gui" && origin.Endpoint.EndpointID != "" && origin.Endpoint.Generation > 0 && origin.Endpoint.HostID != "" && origin.Endpoint.PrincipalID != "" &&
		origin.ConversationID == cmd.ConversationID {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman, PrincipalID: origin.Endpoint.PrincipalID}
	}
	if origin.Kind != "work" || origin.Work == nil {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown}
	}
	producer := origin.Work.Producer
	if origin.Work.WorkOriginID == "" || producer.Kind == "" || producer.ResourceID == "" ||
		producer.PrincipalID == "" || producer.StandingAgentID == "" || producer.ConversationID == "" {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown}
	}
	kind := seam.TranscriptSourceAutomated
	if producer.Kind == "heartbeat.occurrence" {
		kind = seam.TranscriptSourceHeartbeat
	}
	return &seam.TranscriptProvenance{Kind: kind, ProducerKind: producer.Kind,
		ProducerResourceID: producer.ResourceID, WorkOriginID: origin.Work.WorkOriginID,
		StandingAgentID: producer.StandingAgentID, ConversationID: producer.ConversationID}
}
