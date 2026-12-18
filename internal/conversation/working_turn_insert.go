package conversation

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// insertWorkingTurn records one immutable working turn for an operation.
// The caller owns accepted-source qualification. Assistant stream coverage is
// captured once, only when inserting its immutable turn: the newest stream
// frame already appended for the operation. User/tool-result/steering turns
// do not advance assistant text coverage.
func insertWorkingTurn(_ context.Context, operation seam.OpaqueID, turn seam.WorkingTurn) error {
	copy, err := cloneWorkingTurn(turn)
	if err != nil {
		return err
	}
	var cutoff int64 = -1
	if turn.Role == seam.WorkingTurnAssistant {
		cutoff = operationStreamHead(operation)
	}
	work.mu.Lock()
	defer work.mu.Unlock()
	list := work.turns[operation]
	if uint64(len(list))+1 != turn.Sequence {
		return admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
	}
	work.turns[operation] = append(list, storedWorkingTurn{turn: copy, frameCutoff: cutoff})
	return nil
}

// releaseWorkingTurns drops the content of a finished operation's working
// turns: the transcript's message and result lines carry it now. The turns'
// sequence and control links stay, because an inbox claim is settled after the
// operation and asks whether a turn carried its item (inbox_claim_exposure.go).
func releaseWorkingTurns(operation seam.OpaqueID) {
	work.mu.Lock()
	defer work.mu.Unlock()
	list := work.turns[operation]
	if len(list) == 0 || list[0].released {
		return
	}
	kept := make([]storedWorkingTurn, len(list))
	for i, t := range list {
		kept[i] = storedWorkingTurn{frameCutoff: t.frameCutoff, released: true,
			turn: seam.WorkingTurn{Sequence: t.turn.Sequence, Role: t.turn.Role, ControlLinks: t.turn.ControlLinks}}
	}
	work.turns[operation] = kept
}

func appendWorkingSnapshot(turns []storedWorkingTurn) []storedWorkingTurn {
	return append([]storedWorkingTurn(nil), turns...)
}

func sameStoredWorking(a, b []storedWorkingTurn) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func cloneWorkingTurn(turn seam.WorkingTurn) (seam.WorkingTurn, error) {
	raw, err := json.Marshal(turn)
	if err != nil {
		return seam.WorkingTurn{}, err
	}
	var copy seam.WorkingTurn
	err = json.Unmarshal(raw, &copy)
	return copy, err
}
