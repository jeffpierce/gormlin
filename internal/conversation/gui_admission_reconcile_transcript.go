package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Inspect the complete active JSONL before appending; malformed or ambiguous
// history is never repaired or treated as proof of an absent admission.
func ensureActiveGUIResumeTranscript(ctx context.Context, files *TranscriptFiles, cmd seam.SendCommand, accepted seam.Accepted, acceptedJSON []byte) (err error) {
	file, path, transcriptID, info, epoch, err := openWorkReplaySnapshot(ctx, files, string(cmd.ConversationID))
	if err != nil {
		return err
	}
	defer func() { err = errorsJoinClose(err, file) }()
	active, _, err := files.path(string(cmd.ConversationID))
	if err != nil || path != active {
		return journalError(seam.CodeRouteUnavailable, "gui_reconcile_archived", "The original conversation is not active.")
	}
	found := false
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, e := replayLine(ctx, file, fields, string(cmd.ConversationID), transcriptID, "", cmd.CommandID, accepted.OperationID)
		if e != nil {
			return e
		}
		if line.Kind == "result" && line.OperationID == string(accepted.OperationID) {
			return admissionConflict("gui_reconcile_terminal", "The original operation already has a terminal result.")
		}
		if line.Kind != "admission" {
			return nil
		}
		var saved seam.Accepted
		if json.Unmarshal(line.Accepted, &saved) != nil || saved.CommandID == "" || line.Origin == nil {
			return fmt.Errorf("GUI reconciliation: retained admission identity is unavailable")
		}
		if saved.CommandID != cmd.CommandID && line.OperationID != string(accepted.OperationID) {
			return nil
		}
		if found || saved.CommandID != cmd.CommandID || line.OperationID != string(accepted.OperationID) || line.EntryID != admissionEntryID(string(cmd.ConversationID), string(accepted.OperationID)) || line.ConversationGeneration != int64(cmd.ExpectedConversationGeneration) || line.WorkReplay != nil || !sameTranscriptJSON(line.Accepted, acceptedJSON) || !sameJSONValue(line.Origin, cmd.Origin) {
			return admissionConflict("gui_reconcile_retained_changed", "The retained admission does not match the original inbox request.")
		}
		found = true
		return nil
	})
	if err != nil {
		return err
	}
	return verifyWorkReplaySnapshot(ctx, files, string(cmd.ConversationID), path, file, info, epoch)
}
