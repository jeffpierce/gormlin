package config

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObservePreparedProviderCommand reads the live snapshot. found reports whether
// that snapshot is the prepared candidate (its resulting revision is live), in
// which case the receipt the apply built is returned.
func (a *Authority) ObservePreparedProviderCommand(ctx context.Context, p *PreparedProviderCommand) (Snapshot, ProviderCommandReceipt, bool, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigInvalid, "provider_observation_owner", "The provider command observation belongs to a different configuration authority.")
	}
	return a.ObservePreparedProviderCommandTx(ctx, nil, p)
}

// ObservePreparedProviderCommandTx is ObservePreparedProviderCommand for callers
// that still hold a read transaction; it is unused.
func (a *Authority) ObservePreparedProviderCommandTx(_ context.Context, _ *ledger.ReadTx, p *PreparedProviderCommand) (Snapshot, ProviderCommandReceipt, bool, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigInvalid, "provider_observation_owner", "The provider command observation belongs to a different configuration authority.")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	if p.candidate == nil || p.Snapshot().Revision != snapshot.Revision {
		return snapshot, ProviderCommandReceipt{}, false, nil
	}
	if !sameJSON(p.Snapshot().Config, snapshot.Config) {
		return snapshot, ProviderCommandReceipt{}, false, configError(seam.CodeConfigConflict, "provider_observation_snapshot", "The live configuration does not match the prepared provider snapshot.")
	}
	a.log.Debug("prepared provider command observed live", "module", "config", "command_id", p.command.CommandID, "revision", snapshot.Revision)
	return snapshot, ProviderCommandReceipt{CommandID: p.command.CommandID, RequestDigest: p.digest, ExpectedRevision: p.command.ExpectedRevision,
		PriorRevision: p.command.ExpectedRevision, ResultingRevision: snapshot.Revision, Outcome: "applied"}, true, nil
}

// ObserveProviderCommit logs the applied provider handoff and lets the
// consumers observe the live configuration. The receipt is the caller's own
// from ApplyPreparedProviderCommandTx; nothing stores it to check against.
func (a *Authority) ObserveProviderCommit(ctx context.Context, receipt ProviderCommandReceipt) error {
	if a == nil || a.ledger == nil {
		return configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	current, err := a.activeSnapshot()
	if err != nil {
		return err
	}
	if receipt.ResultingRevision > current.Revision {
		return configError(seam.CodeConfigConflict, "provider_observation_mismatch", "The provider command receipt is for a revision that is not live.")
	}
	a.logProviderCommit(receipt)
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
