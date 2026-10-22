package config

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) ObservePreparedProviderCommand(ctx context.Context, p *PreparedProviderCommand) (Snapshot, ProviderCommandReceipt, bool, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigInvalid, "provider_observation_owner", "The provider command observation belongs to a different configuration authority.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	defer tx.Close()
	return a.ObservePreparedProviderCommandTx(ctx, tx, p)
}

// ObservePreparedProviderCommandTx shares the caller-owned read snapshot with
// credential subject/generation reconciliation. It never closes that snapshot.
func (a *Authority) ObservePreparedProviderCommandTx(ctx context.Context, tx *ledger.ReadTx, p *PreparedProviderCommand) (Snapshot, ProviderCommandReceipt, bool, error) {
	if a == nil || a.ledger == nil || tx == nil || !tx.BelongsTo(a.ledger) || p == nil || p.authority != a {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigInvalid, "provider_observation_owner", "The provider command read snapshot does not belong to this authority.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var active uint64
	if err := tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&active); err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	snapshot, err := readRevision(ctx, tx, active)
	if err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	receipt, found, err := lookupProviderCommandTx(ctx, tx, p.command.CommandID, p.digest)
	if err != nil {
		return snapshot, ProviderCommandReceipt{}, false, err
	}
	if !found {
		return snapshot, ProviderCommandReceipt{}, false, nil
	}
	if receipt.ResultingRevision != snapshot.Revision {
		return snapshot, ProviderCommandReceipt{}, false, configError(seam.CodeConfigConflict, "provider_observation_unrelated_revision", "The durable provider receipt does not match the active configuration revision.")
	}
	if p.candidate != nil && !sameJSON(p.Snapshot().Config, snapshot.Config) {
		return snapshot, ProviderCommandReceipt{}, false, configError(seam.CodeConfigConflict, "provider_observation_snapshot", "The durable provider receipt does not match the prepared configuration snapshot.")
	}
	return snapshot, receipt, true, nil
}

func (a *Authority) ObserveProviderCommit(ctx context.Context, receipt ProviderCommandReceipt) error {
	if a == nil || a.ledger == nil {
		return configError(seam.CodePolicyUnavailable, "ledger_missing", "Durable configuration is unavailable.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var raw string
	var savedDigest string
	err = tx.QueryRow(ctx, "SELECT request_digest,receipt_json FROM provider_command_receipts WHERE command_id=? AND receipt_id=?", receipt.CommandID, receipt.ReceiptID).Scan(&savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Close()
		return configError(seam.CodePolicyUnavailable, "provider_observation_missing", "The durable provider command receipt is unavailable.")
	}
	if err != nil {
		_ = tx.Close()
		return err
	}
	var active uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&active); err != nil {
		_ = tx.Close()
		return err
	}
	saved, err := decodeProviderReceipt(raw)
	if err != nil {
		_ = tx.Close()
		return err
	}
	historical, err := readRevision(ctx, tx, saved.ResultingRevision)
	if err != nil {
		_ = tx.Close()
		return err
	}
	current, err := readRevision(ctx, tx, active)
	if err != nil {
		_ = tx.Close()
		return err
	}
	_ = tx.Close()
	if savedDigest != receipt.RequestDigest || !sameJSON(saved, receipt) || historical.Revision != saved.ResultingRevision {
		return configError(seam.CodeConfigConflict, "provider_observation_mismatch", "The durable provider command receipt does not match the requested commit observation.")
	}
	a.logProviderCommit(saved)
	if a.consumerQueue == nil || a.consumerStop == nil {
		return configError(seam.CodePolicyUnavailable, "provider_consumer_unavailable", "Provider configuration consumers are unavailable.")
	}
	return a.refreshConsumers(ctx, current)
}

func (a *Authority) logProviderCommit(receipt ProviderCommandReceipt) {
	routeIDs := make([]string, 0, len(receipt.NewRoutes))
	for _, route := range receipt.NewRoutes {
		routeIDs = append(routeIDs, string(route.RouteInstanceID))
	}
	credentialIDs := make([]string, 0, len(receipt.Credentials))
	accountIDs := make([]string, 0, len(receipt.Credentials))
	sourceIDs := make([]string, 0, len(receipt.Credentials))
	pinIDs := make([]string, 0, len(receipt.Credentials))
	pinRevisions := make([]int64, 0, len(receipt.Credentials))
	for _, coordinate := range receipt.Credentials {
		credentialIDs = append(credentialIDs, string(coordinate.CredentialReferenceID))
		accountIDs = append(accountIDs, string(coordinate.AccountID))
		sourceIDs = append(sourceIDs, string(coordinate.SourceID))
		pinIDs = append(pinIDs, coordinate.PinID)
		pinRevisions = append(pinRevisions, coordinate.PinRevision)
	}
	a.log.Info("provider configuration handoff observed", "module", "config", "receipt", true,
		"command_id", receipt.CommandID, "attempt_id", receipt.AttemptID, "receipt_id", receipt.ReceiptID,
		"source", receipt.Source, "expected_revision", receipt.ExpectedRevision, "prior_revision", receipt.PriorRevision,
		"resulting_revision", receipt.ResultingRevision, "route_ids", routeIDs, "credential_ids", credentialIDs,
		"account_ids", accountIDs, "credential_source_ids", sourceIDs, "subject_pin_ids", pinIDs,
		"subject_pin_revisions", pinRevisions, "category", receipt.Category,
		"outcome", receipt.Outcome)
}

func providerReceiptJSON(receipt ProviderCommandReceipt) ([]byte, error) {
	raw, err := json.Marshal(receipt)
	if err != nil || len(raw) > maxProviderCommandJSONBytes {
		return nil, configError(seam.CodeConfigInvalid, "provider_receipt_size", "The provider command receipt exceeds the bounded size.")
	}
	return bytes.Clone(raw), nil
}
