package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxWorkingTurnsPerAppend = 64

// AppendWorkingTurns appends immutable, contiguous host-owned context. The
// live target is qualified before it is appended; the turns are kept as the
// host wrote them. No append can dispatch or cold-resume work.
func (s *Store) AppendWorkingTurns(ctx context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	if err := validateLiveControlTarget(request.Target); err != nil {
		return 0, err
	}
	if len(request.Turns) == 0 || len(request.Turns) > maxWorkingTurnsPerAppend {
		return 0, admissionProtocol("working_turn_bounds", "The working-turn append is empty or exceeds its bound.")
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if _, err := s.qualifyLiveControlTarget(ctx, request.Target); err != nil {
		return 0, err
	}
	work.mu.Lock()
	saved := appendWorkingSnapshot(work.turns[request.Target.OperationID])
	work.mu.Unlock()
	current := int64(len(saved))
	for i, row := range saved {
		if row.turn.Sequence != uint64(i)+1 {
			return 0, admissionConflict("working_turn_sequence", "Retained working context is not contiguous.")
		}
	}
	if request.ExpectedRevision > uint64(current) {
		return 0, admissionConflict("working_turn_revision", "The working-turn revision is ahead of retained context.")
	}
	exact := true
	for i, turn := range request.Turns {
		want := request.ExpectedRevision + uint64(i) + 1
		if turn.Sequence != want || turn.Sequence == 0 {
			return 0, admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
		}
		_, _, identity, marshalErr := workingTurnPayload(turn)
		if marshalErr != nil {
			return 0, marshalErr
		}
		if turn.Sequence > uint64(len(saved)) {
			if hasWorkingInboxLink(turn) {
				return 0, admissionProtocol("working_turn_inbox_owner", "Inbox delivery links are recorded by the host inbox owner.")
			}
			if err := validateWorkingTurn(turn); err != nil {
				return 0, err
			}
			exact = false
		} else {
			_, _, retained, err := workingTurnPayload(saved[turn.Sequence-1].turn)
			if err != nil {
				return 0, err
			}
			if retained != identity {
				return 0, admissionConflict("working_turn_payload", "The occupied working-turn sequence contains different context.")
			}
			if err := validateWorkingTurn(turn); err != nil {
				return 0, err
			}
		}
	}
	if exact {
		work.mu.Lock()
		unchanged := sameStoredWorking(work.turns[request.Target.OperationID], saved)
		work.mu.Unlock()
		if !unchanged {
			return 0, admissionConflict("working_turn_revision", "Retained context changed during replay qualification.")
		}
		return uint64(current), nil
	}
	var pending []storedWorkingTurn
	for _, turn := range request.Turns {
		if turn.Sequence <= uint64(current) {
			continue
		}
		copy, err := cloneWorkingTurn(turn)
		if err != nil {
			return 0, err
		}
		cutoff := int64(-1)
		if turn.Role == seam.WorkingTurnAssistant {
			cutoff = operationStreamHead(request.Target.OperationID)
		}
		pending = append(pending, storedWorkingTurn{turn: copy, frameCutoff: cutoff})
	}
	work.mu.Lock()
	if !sameStoredWorking(work.turns[request.Target.OperationID], saved) {
		work.mu.Unlock()
		return 0, admissionConflict("working_turn_revision", "Retained context changed while preparing the append.")
	}
	work.turns[request.Target.OperationID] = append(saved, pending...)
	work.mu.Unlock()
	s.log.Debug("conversation.working_turns.appended", "module", "conversation", "operation_id", request.Target.OperationID,
		"turns", len(request.Turns), "revision", request.ExpectedRevision+uint64(len(request.Turns)))
	return request.ExpectedRevision + uint64(len(request.Turns)), nil
}

func hasWorkingInboxLink(turn seam.WorkingTurn) bool {
	for _, link := range turn.ControlLinks {
		if link.InboxItemID != "" {
			return true
		}
	}
	return false
}

// validateWorkingTurn refuses only a turn of a role the provider has no
// message for, or control links on an assistant turn. Nothing is looked up:
// the host wrote the turn, so its usage attempt and control receipts are not
// read back to prove it.
func validateWorkingTurn(turn seam.WorkingTurn) error {
	if turn.Role != seam.WorkingTurnUser && turn.Role != seam.WorkingTurnAssistant {
		return admissionProtocol("working_turn_role", "The working-turn role is invalid.")
	}
	if len(turn.ControlLinks) != 0 && turn.Role != seam.WorkingTurnUser {
		return admissionProtocol("working_turn_control_role", "A control receipt may only link a user working turn.")
	}
	return nil
}

func readWorkingTurns(ctx context.Context, operationID string) (*seam.WorkingTurnSequence, error) {
	work.mu.Lock()
	saved := append([]storedWorkingTurn(nil), work.turns[seam.OpaqueID(operationID)]...)
	work.mu.Unlock()
	if len(saved) == 0 {
		return nil, nil
	}
	out := &seam.WorkingTurnSequence{}
	for index, item := range saved {
		turn, err := cloneWorkingTurn(item.turn)
		if err != nil {
			return nil, err
		}
		if turn.Sequence != uint64(index)+1 {
			return nil, fmt.Errorf("conversation: working-turn sequence %d is not contiguous; expected %d", turn.Sequence, index+1)
		}
		links := append([]seam.WorkingTurnControlLink(nil), turn.ControlLinks...)
		if err := hydrateInboxLinks(ctx, links); err != nil {
			return nil, err
		}
		turn.ControlLinks = links
		out.Turns = append(out.Turns, turn)
	}
	dispatch, found, err := joinDispatch(ctx, seam.OpaqueID(operationID))
	if err != nil {
		return nil, fmt.Errorf("conversation: reconstruct accepted working-turn input: %w", err)
	}
	if !found {
		return nil, admissionProtocol("working_turn_input", "The accepted working-turn input is unavailable.")
	}
	out.Turns = append([]seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: dispatch.Command.Input}}, out.Turns...)
	out.Revision = uint64(len(saved))
	return out, nil
}
