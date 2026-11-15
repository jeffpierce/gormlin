package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseDuplicateAPIKey refuses a pasted key another account already bills
// through: a stored pasted key that is byte-for-byte the same, or an
// environment variable an environment-key account of the same provider route
// reads that currently holds the same value. Either would be one real payer
// shown as two accounts with two billing lanes. It serves Connect and Replace
// key. Only sources the saved graph still references count, and the caller's
// own source (a retried Connect, or the account whose key is being replaced)
// is never a duplicate of itself. When the stored keys cannot be scanned the
// connection proceeds and the log says so: this check protects presentation,
// it never stands between the operator and a working account.
func (a *EnrollmentAdmin) refuseDuplicateAPIKey(ctx context.Context, provider seam.APIKeyProvider, route, sourceID, accountID string, commandID seam.OpaqueID, secret []byte, endpoint ...string) error {
	if a == nil || a.resources == nil || a.config == nil || len(secret) == 0 {
		return nil
	}
	snapshot, err := a.config.Read(ctx)
	if err != nil {
		a.log.Warn("api key duplicate check unavailable; connecting without it", "effect", "the key is connected without checking whether another account already uses it", "module", "providerhost",
			"command_id", commandID, "provider", provider, "route_type_id", route, "cause", "configuration_unavailable")
		return nil
	}
	holders := currentSourceHolders(snapshot)
	if provider == seam.APIKeyProviderOpenAICompat {
		base := ""
		if len(endpoint) > 0 {
			base = endpoint[0]
		}
		holders = compatibleEndpointHolders(snapshot, holders, base)
	}
	if a.resources.Credentials != nil {
		if summaries, err := a.resources.Credentials.ReadSourceSummaries(ctx); err != nil {
			a.log.Warn("api key environment duplicate check unavailable", "effect", "the key is connected without checking whether an environment variable already supplies it", "module", "providerhost",
				"command_id", commandID, "provider", provider, "route_type_id", route, "cause", "source_summary_unavailable")
		} else if existing, found := environmentKeyHolder(summaries, holders, route, sourceID, secret); found {
			a.log.Info("api key connect refused: key already read from the environment", "module", "providerhost", "receipt", true,
				"command_id", commandID, "provider", provider, "route_type_id", route, "account_id", accountID,
				"existing_account_id", existing.AccountID, "existing_source_id", existing.SourceID, "environment_name", existing.EnvName,
				"cause", "api_key_matches_environment")
			return duplicateSourceError("api_key_matches_environment", accountDisplayName(snapshot, existing.AccountID), route, existing.EnvName)
		}
	}
	if a.resources.ProtectedMaterial == nil {
		return nil
	}
	held, holderAccount, unreadable, err := a.pastedKeyHolder(ctx, holders, string(provider), route, sourceID, secret)
	if err != nil {
		a.log.Warn("api key duplicate check unavailable; connecting without it", "effect", "the key is connected without checking whether another account already uses it", "module", "providerhost",
			"command_id", commandID, "provider", provider, "route_type_id", route, "cause", "material_scan_failed")
		return nil
	}
	if unreadable > 0 {
		a.log.Warn("api key duplicate check skipped unreadable stored keys", "effect", "stored keys that could not be read were not compared, so a duplicate may go unnoticed", "module", "providerhost",
			"command_id", commandID, "provider", provider, "route_type_id", route, "unreadable_count", unreadable)
	}
	if held == "" {
		return nil
	}
	a.log.Info("api key connect refused: key already enrolled", "module", "providerhost", "receipt", true,
		"command_id", commandID, "provider", provider, "route_type_id", route, "account_id", accountID,
		"existing_account_id", holderAccount, "existing_source_id", held, "cause", "api_key_already_enrolled")
	return duplicateSourceError("api_key_already_enrolled", accountDisplayName(snapshot, holderAccount), route, "")
}
