package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWakeTx joins immutable source provenance and common inbox admission
// on a writer owned by the caller. It never opens, commits, or rolls back a
// transaction, and it performs no provider work.
func (s *Store) AdmitInboxWakeTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return wake, admissionProtocol("transaction_owner", "The wake admission transaction does not belong to this store.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	// Canonicalization stays inside this caller-owned transaction boundary so
	// the exact bounded command is the one admitted and queued below.
	cmd, acceptedJSON, digest, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return wake, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	wake, err = s.admitWakeTx(ctx, tx, producer, cmd, acceptedJSON, digest, key)
	if err != nil {
		return wake, err
	}
	return wake, nil
}
