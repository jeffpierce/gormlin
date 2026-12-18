package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxWorkingTurnsPerAppend = 64

// AppendWorkingTurns appends immutable, contiguous host-owned context. The
// host wrote the target, so the append records the turns without looking the
// operation up again. A sequence that is already retained is a replay: it is
// skipped without comparing content, so repeating an append is a no-op. No
// append can dispatch or cold-resume work.
func (s *Store) AppendWorkingTurns(_ context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	if err := validateLiveControlTarget(request.Target); err != nil {
		return 0, err
	}
	if len(request.Turns) == 0 || len(request.Turns) > maxWorkingTurnsPerAppend {
		return 0, admissionProtocol("working_turn_bounds", "The working-turn append is empty or exceeds its bound.")
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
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
	var pending []storedWorkingTurn
	for i, turn := range request.Turns {
		want := request.ExpectedRevision + uint64(i) + 1
		if turn.Sequence != want || turn.Sequence == 0 {
			return 0, admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
		}
		if turn.Sequence <= uint64(current) {
			continue // Already retained: a replay is a no-op, never a comparison.
		}
		if err := validateWorkingTurn(turn); err != nil {
			return 0, err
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
	if len(pending) == 0 {
		s.log.Debug("conversation.working_turns.replayed", "module", "conversation", "operation_id", request.Target.OperationID,
			"turns", len(request.Turns), "revision", current)
		return uint64(current), nil
	}
	work.mu.Lock()
	if !sameStoredWorking(work.turns[request.Target.OperationID], saved) {
		work.mu.Unlock()
		return 0, admissionConflict("working_turn_revision", "Retained context changed while preparing the append.")
	}
	work.turns[request.Target.OperationID] = append(saved, pending...)
	work.mu.Unlock()
	s.log.Debug("conversation.working_turns.appended", "module", "conversation", "operation_id", request.Target.OperationID,
		"turns", len(request.Turns), "appended", len(pending), "revision", current+int64(len(pending)))
	return uint64(current) + uint64(len(pending)), nil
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
	if saved[0].released {
		return nil, admissionProtocol("working_turns_released", "This turn is over; its working context is in the saved transcript.")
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
