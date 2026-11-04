package providerhost

import (
	"context"
	"os"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseDuplicateSource refuses a new account that would read exactly the
// credential another account already reads: the same environment variable for
// the same source kind, the same sign-in file, or an environment variable whose
// value is a key another account already holds as a pasted key. Two such
// accounts are one real payer shown as two billing lanes, which is the one
// thing payer selection may never do. Codex never reaches this refusal: every
// Codex account after the first gets its own sign-in home (codex_signin_home.go).
//
// Only sources the saved graph still references count as held. A removed
// account's retired source row is never a holder, so removing an account and
// adding it back on the same key or sign-in works.
//
// A pasted key is checked separately, before the key is stored
// (onboarding_api_key_duplicate.go).
func (a *EnrollmentAdmin) refuseDuplicateSource(ctx context.Context, snapshot config.Snapshot, request seam.ProviderRouteEnrollment, locator string) error {
	route, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(request))
	if !ok || route.native || route.protectedAPI || route.local || route.relay {
		return nil
	}
	envName := ""
	if !route.fileSource {
		envName = request.EnvironmentName
	}
	if envName == "" && locator == "" {
		return nil
	}
	summaries, err := a.resources.Credentials.ReadSourceSummaries(ctx)
	if err != nil {
		a.log.Error("provider enrollment duplicate-source check unavailable", "effect", "the enrollment was refused; nothing was changed", "module", "config", "command_id", request.CommandID,
			"account_id", request.AccountID, "cause", "source_summary_unavailable")
		return enrollmentError(seam.CodeCredentialUnavailable, "enrollment_source_lookup_unavailable")
	}
	holders := currentSourceHolders(snapshot)
	for _, existing := range heldSummaries(summaries, holders) {
		if existing.SourceID == request.CredentialSourceID || existing.Kind != route.sourceKind {
			continue
		}
		sameEnv := envName != "" && existing.Class == credentialauthority.SourceClassEnvironment && existing.EnvName == envName
		sameFile := locator != "" && existing.Class == credentialauthority.SourceClassSignInFile && sameSourcePath(existing.Path, locator)
		if !sameEnv && !sameFile {
			continue
		}
		cause := "enrollment_environment_key_in_use"
		if sameFile {
			cause = "enrollment_sign_in_in_use"
		}
		return a.refuseHeld(snapshot, request, route.descriptor.ID, route.sourceKind, existing, envName, cause)
	}
	if envName == "" {
		return nil
	}
	return a.refuseEnvironmentKeyPasted(ctx, snapshot, request, route.descriptor.ID, holders, envName)
}

// refuseEnvironmentKeyPasted refuses an environment-key account when the
// variable's current value is the very key another account already holds as
// a pasted key for the same provider route.
func (a *EnrollmentAdmin) refuseEnvironmentKeyPasted(ctx context.Context, snapshot config.Snapshot, request seam.ProviderRouteEnrollment, routeType string, holders map[string]sourceHolder, envName string) error {
	keyed, ok := keyedRouteFor(routeType)
	value, present := os.LookupEnv(envName)
	if !ok || !present || value == "" || a.resources.ProtectedMaterial == nil {
		return nil
	}
	key := []byte(value)
	defer zeroSecret(key)
	sourceID, accountID, _, err := a.pastedKeyHolder(ctx, holders, string(keyed.provider), routeType, request.CredentialSourceID, key)
	if err != nil {
		a.log.Warn("environment key duplicate check unavailable; enrolling without it", "effect", "the account is enrolled without checking that another account does not hold the same key", "module", "config", "command_id", request.CommandID,
			"account_id", request.AccountID, "route_type_id", routeType, "environment_name", envName, "cause", "material_scan_failed")
		return nil
	}
	if sourceID == "" {
		return nil
	}
	existing := credentialauthority.SourceSummary{SourceID: sourceID, AccountID: accountID, Class: credentialauthority.SourceClassPastedKey}
	return a.refuseHeld(snapshot, request, routeType, keyed.protectedKind, existing, envName, "enrollment_environment_key_matches_pasted")
}

func (a *EnrollmentAdmin) refuseHeld(snapshot config.Snapshot, request seam.ProviderRouteEnrollment, routeType, kind string, existing credentialauthority.SourceSummary, envName, cause string) error {
	a.log.Info("provider enrollment refused: credential already enrolled", "module", "config", "receipt", true,
		"command_id", request.CommandID, "account_id", request.AccountID, "route_type_id", routeType,
		"source_kind", kind, "existing_account_id", existing.AccountID, "existing_source_id", existing.SourceID,
		"existing_source_class", existing.Class, "environment_name", envName, "cause", cause)
	return duplicateSourceError(cause, accountDisplayName(snapshot, existing.AccountID), routeType, envName)
}

func sameSourcePath(left, right string) bool {
	return left != "" && right != "" && samePath(left, right)
}
