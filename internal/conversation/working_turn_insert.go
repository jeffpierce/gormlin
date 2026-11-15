package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func workingTurnPayload(turn seam.WorkingTurn) (json.RawMessage, json.RawMessage, string, error) {
	content, err := json.Marshal(turn.Content)
	if err != nil {
		return nil, nil, "", err
	}
	canonicalLinks := append([]seam.WorkingTurnControlLink(nil), turn.ControlLinks...)
	for index := range canonicalLinks {
		canonicalLinks[index].InboxProvenance = nil // Derived view, never source authority or replay identity.
	}
	links, err := json.Marshal(canonicalLinks)
	if err != nil {
		return nil, nil, "", err
	}
	body := struct {
		Sequence uint64
		Role     seam.WorkingTurnRole
		Content  json.RawMessage
		Source   seam.OpaqueID
		Links    json.RawMessage
	}{turn.Sequence, turn.Role, content, turn.SourceUsageAttemptID, links}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, "", err
	}
	sum := sha256.Sum256(raw)
	return content, links, hex.EncodeToString(sum[:]), nil
}
