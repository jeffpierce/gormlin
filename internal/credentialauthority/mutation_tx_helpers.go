package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

func (a *Authority) validateMutationTx(tx *ledger.WriteTx) error {
	if a == nil || a.ledger == nil || tx == nil || !tx.BelongsTo(a.ledger) {
		return storageFailure("mutation_transaction_owner")
	}
	a.mu.RLock()
	closed := a.closed
	a.mu.RUnlock()
	if closed {
		return unavailableFailure("authority_closed")
	}
	return nil
}
