package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmissionLine is one "admission" line of a transcript file: the accepted
// payload (operator input, inbox items, provenance) of an operation, written
// when the turn was admitted.
type AdmissionLine struct {
	EntryID     string
	OperationID string
	Generation  int64
	Accepted    json.RawMessage
	Origin      seam.AcceptedOrigin
	At          time.Time
}

func admissionEntryID(conversationID, operationID string) string {
	return digestID(conversationID + "\x00admission\x00" + operationID)
}

// AppendAdmission durably records the accepted payload of an operation at
// admission, before any effect starts, so the operator's input survives a
// process death mid-turn. Admission lines never join provider history.
func (f *TranscriptFiles) AppendAdmission(ctx context.Context, conversationID, operationID string, generation int64, accepted json.RawMessage, origin seam.AcceptedOrigin, grant ...*seam.OperatorGrantSnapshot) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	if operationID == "" || len(accepted) == 0 {
		return TranscriptFileRef{}, errors.New("conversation transcript admission identity is incomplete")
	}
	return f.appendLineContext(ctx, conversationID, transcriptFileLine{EntryID: admissionEntryID(conversationID, operationID), Kind: "admission",
		ConversationGeneration: generation, OperationID: operationID, At: time.Now().UTC(),
		Accepted: append(json.RawMessage(nil), accepted...), Origin: &origin, OperatorGrant: admissionOperatorGrant(grant)})
}

// AppendWorkAdmission keeps the frozen work command on the same deterministic
// admission line as its acceptance. Retrying the exact line rechecks Sync.
func (f *TranscriptFiles) AppendWorkAdmission(ctx context.Context, conversationID, operationID string, generation int64, accepted json.RawMessage, origin seam.AcceptedOrigin, command seam.WorkDispatchCommand, grant ...*seam.OperatorGrantSnapshot) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	payload := &workReplayPayload{Version: 1, Sequence: normalizedWorkSequence(command.Sequence), Command: command}
	line := transcriptFileLine{EntryID: admissionEntryID(conversationID, operationID), Kind: "admission", ConversationID: conversationID,
		ConversationGeneration: generation, OperationID: operationID, At: time.Now().UTC(), Accepted: append(json.RawMessage(nil), accepted...), Origin: &origin, WorkReplay: payload, OperatorGrant: admissionOperatorGrant(grant)}
	if err := validateWorkReplayLine(line); err != nil {
		return TranscriptFileRef{}, err
	}
	return f.appendLineContext(ctx, conversationID, line)
}

func admissionOperatorGrant(grants []*seam.OperatorGrantSnapshot) *seam.OperatorGrantSnapshot {
	if len(grants) == 0 {
		return nil
	}
	return grants[0].Clone()
}
