package conversation

import (
	"context"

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
		command, found, err := joinRolloverCommandFor(ctx, current.ConversationID)
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if !found {
			break
		}
		record, err := readContextRolloverTx(ctx, q, command)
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
		bootstrapCommand, bootstrap, err := joinRolloverBootstrap(ctx, successor.ConversationID)
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if bootstrapCommand != string(command) || bootstrap == "" || bootstrap != record.Bootstrap {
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
			_, more, moreErr := joinRolloverCommandFor(ctx, current.ConversationID)
			if moreErr != nil {
				return seam.ConversationCoordinate{}, false, nil, moreErr
			}
			if more {
				return seam.ConversationCoordinate{}, false, nil, admissionProtocol("child_result_rollover_depth", "The committed rollover chain exceeds its traversal bound.")
			}
		}
	}
	return current, moved, chain, nil
}

func rolloverOwnsParentCoordinateTx(ctx context.Context, _ catalogReader, record seam.ContextRollover, parent seam.ConversationCoordinate) (bool, error) {
	return joinRolloverOwnsParent(ctx, record, parent)
}

func (s *Store) admitChildResultWakeTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	destination, moved, _, err := childResultDestinationTx(ctx, nil, cmd.Source)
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
	return s.admitWakeTxWithSource(ctx, nil, producer, canonical, accepted, digest, key, moved)
}
