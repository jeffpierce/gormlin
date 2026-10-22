package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultDestinationTx follows only committed, durable context-rollover
// links. The first coordinate must be retained in the predecessor and either
// be its committed closeout head or the exact head named by its source op.
// Later edges continue by conversation identity. No route/Main lookup.
func childResultDestinationTx(ctx context.Context, q catalogReader, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, bool, map[seam.OpaqueID]struct{}, error) {
	current, moved := parent, false
	chain := make(map[seam.OpaqueID]struct{})
	seen := map[seam.OpaqueID]bool{parent.ConversationID: true}
	for depth := 0; depth < 64; depth++ {
		var command string
		err := q.QueryRow(ctx, `SELECT command_id FROM conversation_context_rollovers WHERE predecessor_conversation_id=?`, string(current.ConversationID)).Scan(&command)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		record, err := readContextRolloverTx(ctx, q, seam.OpaqueID(command))
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if record.Phase != "committed" || record.Successor == nil {
			break
		}
		predecessor := record.Predecessor
		parentOwned := moved
		if !moved {
			parentOwned, err = rolloverOwnsParentCoordinateTx(ctx, q, record, parent)
			if err != nil {
				return seam.ConversationCoordinate{}, false, nil, err
			}
		}
		if predecessor.ConversationID != current.ConversationID || predecessor.StandingAgentID != current.StandingAgentID ||
			!parentOwned || record.Writer.Principal != string(predecessor.StandingAgentID) ||
			record.SessionMemoryRef == "" || record.HandoffMemoryRef == "" || record.Bootstrap == "" {
			return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_provenance", "The committed rollover chain does not match the captured parent.")
		}
		successor := *record.Successor
		if successor.ConversationID == "" || successor.StandingAgentID != parent.StandingAgentID || seen[successor.ConversationID] {
			return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_chain", "The committed rollover chain is invalid.")
		}
		var bootstrapCommand, bootstrap string
		if err = q.QueryRow(ctx, `SELECT command_id,content FROM conversation_context_bootstraps WHERE successor_conversation_id=?`, string(successor.ConversationID)).Scan(&bootstrapCommand, &bootstrap); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_bootstrap", "The committed rollover bootstrap is missing.")
			}
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if bootstrapCommand != command || bootstrap == "" || bootstrap != record.Bootstrap {
			return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_bootstrap", "The committed rollover bootstrap does not match its successor.")
		}
		chain[successor.ConversationID] = struct{}{}
		current, err = coordinateTx(ctx, q, successor.ConversationID)
		if err != nil || current.StandingAgentID != parent.StandingAgentID {
			if err != nil {
				return seam.ConversationCoordinate{}, false, nil, err
			}
			return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_successor", "The committed rollover successor changed standing identity.")
		}
		seen[current.ConversationID] = true
		moved = true
		if depth == 63 {
			var more int
			if err = q.QueryRow(ctx, `SELECT count(*) FROM conversation_context_rollovers WHERE predecessor_conversation_id=?`, string(current.ConversationID)).Scan(&more); err != nil {
				return seam.ConversationCoordinate{}, false, nil, err
			}
			if more != 0 {
				return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_depth", "The committed rollover chain exceeds its traversal bound.")
			}
		}
	}
	return current, moved, chain, nil
}

func rolloverOwnsParentCoordinateTx(ctx context.Context, q catalogReader, record seam.ContextRollover, parent seam.ConversationCoordinate) (bool, error) {
	var retained int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM conversation_heads WHERE conversation_id=? AND head_id=? AND generation=?`,
		string(parent.ConversationID), string(parent.HeadID), parent.Generation).Scan(&retained); err != nil {
		return false, err
	} else if retained != 1 {
		return false, nil
	}
	if parent == record.Predecessor {
		return true, nil
	}
	if parent.ConversationID != record.Predecessor.ConversationID || parent.StandingAgentID != record.Predecessor.StandingAgentID || record.SourceOperationID == "" {
		return false, nil
	}
	var requestJSON string
	if err := q.QueryRow(ctx, `SELECT request_json FROM conversation_context_rollovers WHERE command_id=?`, string(record.CommandID)).Scan(&requestJSON); err != nil {
		return false, err
	}
	var saved struct{ Request seam.ContextRolloverStart }
	if json.Unmarshal([]byte(requestJSON), &saved) != nil || saved.Request.SourceOperationID != record.SourceOperationID ||
		saved.Request.ExpectedHeadID != parent.HeadID || saved.Request.ExpectedGeneration != parent.Generation {
		return false, nil
	}
	var conversation, state, expectedHead, outputHead string
	var active, expectedGeneration, outputGeneration int
	err := q.QueryRow(ctx, `SELECT d.conversation_id,d.state,d.active,d.expected_head_id,d.expected_generation,h.head_id,h.generation
		FROM dispatch_intents d JOIN operations o ON o.operation_id=d.operation_id
		JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=o.message_id
		JOIN messages m ON m.message_id=o.message_id
		WHERE d.operation_id=? AND m.role='assistant'`, string(record.SourceOperationID)).
		Scan(&conversation, &state, &active, &expectedHead, &expectedGeneration, &outputHead, &outputGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return conversation == string(parent.ConversationID) && state == "completed" && active == 0 &&
		expectedHead == string(parent.HeadID) && expectedGeneration == parent.Generation &&
		outputHead == string(record.Predecessor.HeadID) && outputGeneration == record.Predecessor.Generation, nil
}

func (s *Store) admitChildResultWakeTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	destination, moved, _, err := childResultDestinationTx(ctx, tx, cmd.Source)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	cmd.Destination = destination
	canonical, accepted, digest, err := canonicalizeWakeCommand(cmd)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return seam.WakeAdmission{}, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	return s.admitWakeTxWithSource(ctx, tx, producer, canonical, accepted, digest, key, moved)
}
