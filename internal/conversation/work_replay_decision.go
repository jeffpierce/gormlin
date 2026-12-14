package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workDecisionFact = "work_admission_decision_v1"

type workReplayDecision struct {
	Version  int                        `json:"version"`
	Producer seam.WorkProducerIdentity  `json:"producer"`
	Decision seam.WorkAdmissionDecision `json:"decision"`
}

func workDecisionEntryID(conversation string, command seam.OpaqueID) string {
	raw, _ := json.Marshal([]string{"work-admission-decision-v1", conversation, string(command)})
	return digestID(string(raw))
}

// appendWorkDecision appends the decision as one fact line. The caller keeps
// the decision pending when the append fails, so a retry writes it again.
func (f *TranscriptFiles) appendWorkDecision(ctx context.Context, conversation string, producer seam.WorkProducerIdentity, decision seam.WorkAdmissionDecision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(workReplayDecision{Version: 1, Producer: producer, Decision: decision})
	if err != nil {
		return fmt.Errorf("encode work decision: %w", err)
	}
	_, err = f.appendLineContext(ctx, conversation, transcriptFileLine{EntryID: workDecisionEntryID(conversation, decision.Command.CommandID), Kind: factKinds, Fact: workDecisionFact, At: time.Now().UTC(), Value: raw})
	return err
}
