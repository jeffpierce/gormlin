package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// commitProvenance is who sent a turn's user message, read from the accepted
// origin this process holds for the operation (journal_book.go): a send from
// the GUI is human, a work origin is automated, or heartbeat when its
// producer is a heartbeat occurrence. It is written on the user message line
// at commit, so a transcript states its own sources after a restart.
func commitProvenance(operationID string) *seam.TranscriptProvenance {
	intent, ok := dispatchIntentFor(operationID)
	if !ok {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown}
	}
	origin := intent.Origin
	switch {
	case origin.InboxOperator != nil && !*origin.InboxOperator:
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown, PrincipalID: origin.Endpoint.PrincipalID}
	case origin.Kind == "local-gui" && origin.Endpoint.PrincipalID != "":
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman, PrincipalID: origin.Endpoint.PrincipalID}
	case origin.Kind == "work" && origin.Work != nil:
		p := origin.Work.Producer
		kind := seam.TranscriptSourceAutomated
		if p.Kind == "heartbeat.occurrence" {
			kind = seam.TranscriptSourceHeartbeat
		}
		return &seam.TranscriptProvenance{Kind: kind, ProducerKind: p.Kind, ProducerResourceID: p.ResourceID,
			WorkOriginID: origin.Work.WorkOriginID, StandingAgentID: p.StandingAgentID, ConversationID: p.ConversationID}
	}
	return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown}
}
