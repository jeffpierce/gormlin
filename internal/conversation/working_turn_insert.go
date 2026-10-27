package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type workingTurnQuerier interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// insertWorkingTurnTx records one immutable working turn for an operation.
// The caller owns accepted-source qualification. Assistant stream coverage is
// captured once, only when inserting its immutable turn: the newest stream
// frame already appended for the operation. User/tool-result/steering turns
// do not advance assistant text coverage.
func insertWorkingTurnTx(_ context.Context, _ *ledger.WriteTx, operation seam.OpaqueID, turn seam.WorkingTurn) error {
	work.mu.Lock()
	defer work.mu.Unlock()
	var cutoff int64 = -1
	if turn.Role == seam.WorkingTurnAssistant {
		cutoff = 0
		for key, frame := range work.frames {
			if key.operation == operation && frame.SchemaVersion == seam.SchemaStreamEvent && frame.ConversationSequence > cutoff {
				cutoff = frame.ConversationSequence
			}
		}
	}
	list := work.turns[operation]
	if uint64(len(list))+1 != turn.Sequence {
		return admissionConflict("working_turn_sequence", "Working turns must use the next contiguous positive sequence.")
	}
	work.turns[operation] = append(list, storedWorkingTurn{turn: turn, frameCutoff: cutoff})
	return nil
}

func workingTurnPayload(turn seam.WorkingTurn) (json.RawMessage, json.RawMessage, string, error) {
	content, err := json.Marshal(turn.Content)
	if err != nil {
		return nil, nil, "", err
	}
	canonicalLinks := append([]seam.WorkingTurnControlLink(nil), turn.ControlLinks...)
	if turn.ControlLinks != nil && canonicalLinks == nil {
		canonicalLinks = []seam.WorkingTurnControlLink{}
	}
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
