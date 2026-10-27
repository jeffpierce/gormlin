package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

// validateMutationTx checks the authority is usable. The transaction argument
// is retired: mutations apply to the in-process state and settings.json.
func (a *Authority) validateMutationTx(_ *ledger.WriteTx) error {
	if a == nil || a.state == nil {
		return storageFailure("mutation_authority_missing")
	}
	return a.open()
}
