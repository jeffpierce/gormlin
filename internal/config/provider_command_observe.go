package config

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObservePreparedProviderCommand reads the saved projection, then reconciles
// the live snapshot to this command's exact prior or proposed side. Its retained
// in-process receipt is returned only for the proposed side.
func (a *Authority) ObservePreparedProviderCommand(_ context.Context, p *PreparedProviderCommand) (Snapshot, ProviderCommandReceipt, bool, error) {
	if a == nil || a.homes == nil || p == nil || p.authority != a {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigInvalid, "provider_observation_owner", "The provider command observation belongs to a different configuration authority.")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.palaceProfilesBindingMu.Lock()
	defer a.palaceProfilesBindingMu.Unlock()
	var raw json.RawMessage
	found, err := a.homes.Settings.ReadStored(settingsSection, &raw)
	if err != nil || !found {
		return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodePolicyUnavailable, "provider_observation_read", "Saved provider configuration is unavailable for reconciliation.")
	}
	saved, _, _, err := decodeStoredConfig(raw)
	if err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	savedProjection, err := configForStorage(saved)
	if err != nil {
		return Snapshot{}, ProviderCommandReceipt{}, false, err
	}
	proposed := p.Snapshot()
	for _, candidate := range []Snapshot{proposed, p.prior} {
		projection, err := configForStorage(candidate.Config)
		if err != nil || !sameJSON(savedProjection, projection) {
			continue
		}
		committed := candidate.Revision == proposed.Revision
		a.mu.Lock()
		if a.revision != p.prior.Revision && a.revision != proposed.Revision {
			a.mu.Unlock()
			return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigConflict, "provider_observation_revision", "The configuration revision no longer belongs to this publication.")
		}
		a.config, a.revision, a.source = cloneConfig(candidate.Config), candidate.Revision, candidate.Source
		a.publishPagePermissionsLocked()
		if candidate.palaceProfilesEdit {
			a.palaceProfilesIntent = candidate.Revision
		} else if a.palaceProfilesIntent > candidate.Revision {
			a.palaceProfilesIntent = 0
		}
		a.mu.Unlock()
		if committed {
			return candidate, cloneProviderReceipt(p.receipt), true, nil
		}
		return candidate, ProviderCommandReceipt{}, false, nil
	}
	return Snapshot{}, ProviderCommandReceipt{}, false, configError(seam.CodeConfigConflict, "provider_observation_snapshot", "The saved configuration matches neither side of the prepared publication.")
}

// ObserveProviderCommit logs the applied provider handoff and lets the
// consumers observe the live configuration. The receipt is the caller's own
// from ApplyPreparedProviderCommand; nothing stores it to check against.
func (a *Authority) ObserveProviderCommit(ctx context.Context, receipt ProviderCommandReceipt) error {
	if a == nil || a.homes == nil {
		return configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := a.activeSnapshot()
	if err != nil {
		return err
	}
	a.logProviderCommit(receipt)
	if a.consumerQueue == nil || a.consumerStop == nil {
		return configError(seam.CodePolicyUnavailable, "provider_consumer_unavailable", "Provider configuration consumers are unavailable.")
	}
	// This observer finishes provider publication, not the independent Palace
	// effect. A joined control receipt reports the latter's current failure;
	// standalone provider changes retain its native status and consumer log.
	_, err = a.readWithConsumerErrors(ctx)
	return withoutPalaceProfileErrors(err)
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
