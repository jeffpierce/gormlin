package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayPayload is part of an admission line, not a separate ledger.
type workReplayPayload struct {
	Version  int                      `json:"version"`
	Sequence uint64                   `json:"sequence"`
	Command  seam.WorkDispatchCommand `json:"command"`
}

func normalizedWorkSequence(sequence uint64) uint64 {
	if sequence == 0 {
		return 1
	}
	return sequence
}

func validateWorkReplayLine(line transcriptFileLine) error {
	p := line.WorkReplay
	if line.Kind != "admission" || p == nil || p.Version != 1 || p.Sequence != normalizedWorkSequence(p.Command.Sequence) || line.Origin == nil || line.Origin.Kind != "work" || line.Origin.Work == nil {
		return fmt.Errorf("work replay: invalid admission format")
	}
	work := line.Origin.Work
	cmd := p.Command
	if !boundedIdentity(string(cmd.CommandID), 512) || !boundedIdentity(string(cmd.WorkOriginID), 512) || !boundedIdentity(string(work.InvocationID), 512) || !boundedIdentity(string(work.OriginOperationID), 512) || !validProducerIdentity(work.Producer) || (work.Producer.PrincipalID != "" && !boundedIdentity(string(work.Producer.PrincipalID), 512)) || work.WorkOriginID != cmd.WorkOriginID || cmd.Target.ConversationID != seam.OpaqueID(line.ConversationID) || line.Origin.ConversationID != seam.OpaqueID(line.ConversationID) {
		return fmt.Errorf("work replay: invalid origin identity")
	}
	if line.Origin.Endpoint.PrincipalID != "" && work.Producer.PrincipalID != "" && line.Origin.Endpoint.PrincipalID != work.Producer.PrincipalID {
		return fmt.Errorf("work replay: origin principal mismatch")
	}
	raw, err := json.Marshal(cmd)
	if err != nil || len(raw) > seam.MaxWorkCommandBytes || len(line.Accepted) == 0 || len(line.Accepted) > seam.MaxJournalPayload {
		return fmt.Errorf("work replay: admission exceeds its bounds")
	}
	var accepted seam.Accepted
	if json.Unmarshal(line.Accepted, &accepted) != nil || accepted.SchemaVersion != seam.SchemaAccepted || accepted.State != seam.AcceptanceAccepted || accepted.OperationID != seam.OpaqueID(line.OperationID) || accepted.CommandID != cmd.CommandID || accepted.ConversationID != seam.OpaqueID(line.ConversationID) || accepted.StandingAgentID != cmd.Target.StandingAgentID || accepted.ExpectedConversationGeneration != int(line.ConversationGeneration) || accepted.ReceiptID == "" {
		return fmt.Errorf("work replay: acceptance identity mismatch")
	}
	return nil
}
