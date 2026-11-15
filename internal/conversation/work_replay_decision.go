package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workDecisionFact = "work_admission_decision_v1"
const maxReplayDecisionBytes = 2*seam.MaxJournalPayload + 64<<10

type workReplayDecision struct {
	Version  int                        `json:"version"`
	Producer seam.WorkProducerIdentity  `json:"producer"`
	Decision seam.WorkAdmissionDecision `json:"decision"`
}

func workDecisionEntryID(conversation string, command seam.OpaqueID) string {
	raw, _ := json.Marshal([]string{"work-admission-decision-v1", conversation, string(command)})
	return digestID(string(raw))
}

func validateWorkReplayDecision(conversation string, value workReplayDecision) error {
	d, p := value.Decision, value.Producer
	cmd, observed := d.Command, d.Observation
	if value.Version != 1 || d.SchemaVersion != seam.WorkAdmissionDecisionSchema || !validProducerIdentity(p) ||
		(p.PrincipalID != "" && !boundedIdentity(string(p.PrincipalID), 512)) ||
		!boundedIdentity(string(d.DecisionID), 512) || !boundedIdentity(string(d.ReceiptID), 512) ||
		!boundedIdentity(string(d.WorkOriginID), 512) || !boundedIdentity(string(cmd.CommandID), 512) ||
		d.WorkOriginID != cmd.WorkOriginID || cmd.Target.ConversationID != seam.OpaqueID(conversation) ||
		observed.SchemaVersion != seam.SchemaAccepted || observed.OperationID == "" || observed.CommandID != cmd.CommandID ||
		observed.ConversationID != cmd.Target.ConversationID || observed.StandingAgentID != cmd.Target.StandingAgentID || d.CreatedAt.IsZero() {
		return fmt.Errorf("work replay: invalid decision identity")
	}
	if observed.State != seam.AcceptanceRejected && observed.State != seam.AcceptanceHeld {
		return fmt.Errorf("work replay: decision is not a refusal or hold")
	}
	if (observed.State == seam.AcceptanceRejected && observed.Error == nil) || (observed.State == seam.AcceptanceHeld && observed.Hold == nil) {
		return fmt.Errorf("work replay: decision lacks its observed reason")
	}
	switch d.Outcome {
	case seam.OutcomeFailed, seam.OutcomeHeld, seam.OutcomeCancelled, seam.OutcomeInterrupted:
	default:
		return fmt.Errorf("work replay: invalid decision outcome")
	}
	command, commandErr := json.Marshal(cmd)
	observation, observationErr := json.Marshal(observed)
	if commandErr != nil || observationErr != nil || len(command) > seam.MaxWorkCommandBytes || len(observation) > seam.MaxJournalPayload {
		return fmt.Errorf("work replay: decision exceeds its bounds")
	}
	return nil
}

// appendWorkDecision saves this exact pre-provider observation. The caller
// retains the same immutable decision if a write may have happened.
func (f *TranscriptFiles) appendWorkDecision(ctx context.Context, conversation string, producer seam.WorkProducerIdentity, decision seam.WorkAdmissionDecision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	value := workReplayDecision{Version: 1, Producer: producer, Decision: decision}
	if err := validateWorkReplayDecision(conversation, value); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > maxReplayDecisionBytes {
		return fmt.Errorf("work replay: decision cannot be retained within its bound")
	}
	_, err = f.appendLineContext(ctx, conversation, transcriptFileLine{EntryID: workDecisionEntryID(conversation, decision.Command.CommandID), Kind: factKinds, Fact: workDecisionFact, At: time.Now().UTC(), Value: raw})
	return err
}
