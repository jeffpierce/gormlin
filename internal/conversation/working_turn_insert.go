package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type workingTurnQuerier interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// The caller owns accepted-source qualification and the commit transaction.
// Capture assistant stream coverage once, only when inserting its immutable
// row. User/tool-result/steering rows do not advance assistant text coverage.
func insertWorkingTurnTx(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID, turn seam.WorkingTurn) error {
	content, links, digest, err := workingTurnPayload(turn)
	if err != nil {
		return err
	}
	var cutoff any
	if turn.Role == seam.WorkingTurnAssistant {
		var sequence int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(conversation_sequence),0) FROM conversation_frames
   WHERE operation_id=? AND schema_version=?`, operation, seam.SchemaStreamEvent).Scan(&sequence); err != nil {
			return err
		}
		cutoff = sequence
	}
	_, err = tx.Exec(ctx, `INSERT INTO live_control_working_turns
  (operation_id,sequence,role,content_json,source_usage_attempt_id,control_links_json,digest,created_at,source_frame_sequence)
  VALUES(?,?,?,?,?,?,?,?,?)`, operation, turn.Sequence, string(turn.Role), string(content),
		turn.SourceUsageAttemptID, string(links), digest, time.Now().UTC().Format(time.RFC3339Nano), cutoff)
	return err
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
