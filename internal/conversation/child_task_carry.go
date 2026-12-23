package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A steer can cut a worker's turn off before its request left. No history has
// that turn (seam.KeptInHistory), so its whole input belongs to the task's next
// turn, in front of what came since. The queued items it had claimed are back
// in the inbox (message.returnCutTurnInput). What the host put in itself was
// never queued: the brief, or the host's message with the answer to a
// task_hold. That part is read here from the saved chat, so a restart between
// the two turns does not lose it either.

const hostMessageID = "host-message:"

// hostMessage is input the host puts in a turn's batch without queueing it.
func hostMessage(key, conversation seam.OpaqueID, content seam.Content, at time.Time) seam.InboxItem {
	return seam.InboxItem{ItemID: hostMessageID + key, ConversationID: conversation, Origin: seam.InboxOriginWake, SourceRef: "Host",
		Content: content, State: seam.InboxStatePending, Revision: 1, CreatedAt: at}
}

// carriedInput is what the host had put in the task's last turn, when a steer
// cut that turn off and no history has it. A turn carries what it was given
// itself, so several cut turns in a row lose nothing.
func (s *Store) carriedInput(ctx context.Context, origin, conversation seam.OpaqueID) ([]seam.InboxItem, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	cut := lastTaskTurn(st.originResults(origin))
	if cut == nil || cut.TaskTurn.InterruptedBy == "" {
		return nil, nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	results, _, admissions, err := files.TerminalResults(ctx, string(conversation))
	if err != nil {
		return nil, err
	}
	operation := cut.Source.OperationID
	for _, line := range results {
		var ended seam.Result
		if line.OperationID != string(operation) {
			continue
		}
		if err = json.Unmarshal(line.Result, &ended); err != nil {
			return nil, err
		}
		if seam.KeptInHistory(ended.Outcome, ended.PartialCommitted) {
			return nil, nil
		}
	}
	var accepted seam.Accepted
	admission, found := admissions[string(operation)]
	if found {
		err = json.Unmarshal(admission.Accepted, &accepted)
	}
	if err != nil || !found {
		s.log.Warn("conversation.work.cut_turn_input_missing", "module", "conversation", "work_origin_id", origin, "cut_operation_id", operation,
			"conversation_id", conversation, "cause", err, "effect", "the next turn is not started without the input of the one a steer cut off")
		return nil, admissionProtocol("cut_turn_input_missing", "The input of the interrupted turn is not in the worker's saved chat, so its next turn was not started.")
	}
	var carried []seam.InboxItem
	for _, item := range accepted.InboxItems {
		if strings.HasPrefix(string(item.ItemID), hostMessageID) {
			carried = append(carried, item)
		}
	}
	if len(accepted.InboxItems) == 0 && accepted.Input != nil && len(accepted.Input.Blocks) != 0 {
		carried = []seam.InboxItem{hostMessage(operation, conversation, *accepted.Input, accepted.CreatedAt)}
	}
	s.log.Info("conversation.work.cut_turn_input_carried", "module", "conversation", "receipt", true, "work_origin_id", origin,
		"cut_operation_id", operation, "conversation_id", conversation, "host_items", len(carried), "queued_items", len(accepted.InboxItems)-len(carried),
		"cause", "the turn was cut off before its request left, so no history has its input")
	return carried, nil
}

// lastTaskTurn is the newest saved turn of the task itself. A turn the operator
// started by typing in the worker's chat while the task waited is not one.
func lastTaskTurn(results []seam.ChildResultObservation) *seam.ChildResultObservation {
	for i := len(results) - 1; i >= 0; i-- {
		if results[i].TaskTurn != nil && results[i].Source.Kind != childSourceConversation {
			return &results[i]
		}
	}
	return nil
}
