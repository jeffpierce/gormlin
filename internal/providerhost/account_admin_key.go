package providerhost

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxReplacementKeyBytes = 64 * 1024
	keyVerifyTimeout       = 20 * time.Second
)

// keyVerifier lists models with a candidate key, exactly as onboarding Connect
// does. Tests may substitute it; production uses listModelsWithKey.
type keyVerifier func(ctx context.Context, provider seam.APIKeyProvider, key string) (int, string)

// listModelsWithKey returns the observed model count, or the closed cause the
// listing failed with. It never returns or logs the key.
func listModelsWithKey(ctx context.Context, provider seam.APIKeyProvider, key string) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, keyVerifyTimeout)
	defer cancel()
	models, err := onboardingkey.ListProviderModels(ctx, provider, key)
	if err == nil {
		return len(models), ""
	}
	var typed *onboardingkey.Error
	if errors.As(err, &typed) && typed != nil && typed.Cause != "" {
		return 0, typed.Cause
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return 0, "request_timeout"
	}
	return 0, "provider_unavailable"
}

// keyedRoute is one route type whose credential can be a pasted key: the
// onboarding provider it verifies against and the protected source kind that
// reads the key Gormlin stores.
type keyedRoute struct {
	provider      seam.APIKeyProvider
	protectedKind string
}

func keyedRouteFor(routeType string) (keyedRoute, bool) {
	switch routeType {
	case providerconfig.RouteTypeOpenAIAPIHTTP:
		return keyedRoute{seam.APIKeyProviderOpenAI, credentialsource.OpenAIProtectedAPIKeySource}, true
	case providerconfig.RouteTypeAnthropicAPIMessages:
		return keyedRoute{seam.APIKeyProviderAnthropic, credentialsource.AnthropicProtectedAPIKeySource}, true
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		return keyedRoute{seam.APIKeyProviderGemini, credentialsource.GeminiProtectedAPIKeySource}, true
	case providerconfig.RouteTypeOpenAICompatHTTP:
		return keyedRoute{seam.APIKeyProviderOpenAICompat, credentialsource.OpenAICompatProtectedAPIKeySource}, true
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP:
		return keyedRoute{seam.APIKeyProviderOllama, credentialsource.OllamaProtectedAPIKeySource}, true
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		return keyedRoute{seam.APIKeyProviderAnthropicSubscriptionToken, credentialsource.AnthropicSubscriptionProtectedTokenSource}, true
	}
	return keyedRoute{}, false
}

// planReplaceKey verifies the new key, refuses a key another account already
// holds, and plans a source replacement on the account's one keyed route. A
// metered API source that read an environment variable is converted to the
// stored key (same source identity, payer and routes). A Claude subscription
// sign-in is never converted to a pasted token (the project lead's setup-token veto).
func (a *AccountAdmin) planReplaceKey(ctx context.Context, snapshot config.Snapshot, state config.ProviderState, request seam.ProviderAccountUpdate, secret []byte, endpoint seam.SurfaceEndpoint) (accountUpdatePlan, error) {
	var plan accountUpdatePlan
	var route providerconfig.Route
	var keyed keyedRoute
	found := 0
	for _, candidate := range state.Desired.Routes {
		if candidate.AccountID != request.AccountID {
			continue
		}
		if k, ok := keyedRouteFor(candidate.TypeID); ok {
			route, keyed = candidate, k
			found++
		}
	}
	if found == 0 {
		return plan, accountError(seam.CodeConfigConflict, "account_has_no_key")
	}
	if found > 1 {
		return plan, accountError(seam.CodeConfigConflict, "account_key_routes_ambiguous")
	}
	var ref providerconfig.CredentialReference
	for _, candidate := range state.Desired.Credentials {
		if candidate.ID == route.CredentialID {
			ref = candidate
		}
	}
	if ref.ID == "" || ref.AccountID != request.AccountID {
		return plan, accountError(seam.CodeConfigConflict, "account_credential_missing")
	}
	summaries, err := sourceSummariesByID(ctx, a.resources.Credentials)
	if err != nil {
		return plan, accountError(seam.CodeCredentialUnavailable, "account_source_lookup_unavailable")
	}
	current, ok := summaries[ref.SourceID]
	if !ok {
		return plan, accountError(seam.CodeConfigConflict, "account_credential_missing")
	}
	convert := current.Kind != keyed.protectedKind
	if convert && current.Class != credentialauthority.SourceClassEnvironment {
		return plan, accountError(seam.CodeConfigConflict, "account_has_no_key")
	}
	if convert && route.TypeID == providerconfig.RouteTypeAnthropicSubscriptionMessages {
		// the project lead vetoed pasted setup tokens for the Claude subscription until
		// their refresh exists; only an already-pasted token is replaced.
		return plan, accountError(seam.CodeConfigConflict, "account_has_no_key")
	}
	count, cause := 0, ""
	if route.TypeID == providerconfig.RouteTypeOpenAICompatHTTP {
		count, cause = a.verifyCompatKey(ctx, route, secret, request.CommandID)
	} else {
		count, cause = a.verifyKey(ctx, keyed.provider, string(secret))
	}
	if cause == "credential_rejected" || cause == "api_key_invalid" {
		a.log.Info("replacement key rejected by provider; nothing saved", "module", "config", "receipt", true, "command_id", request.CommandID,
			"account_id", request.AccountID, "provider", keyed.provider, "cause", cause)
		return plan, accountError(seam.CodeAuthRejected, "account_key_rejected")
	}
	if cause != "" {
		a.log.Warn("replacement key could not be verified; saving without proof", "effect", "the replacement key is saved without being proven against the provider", "module", "config", "command_id", request.CommandID,
			"account_id", request.AccountID, "provider", keyed.provider, "cause", cause)
	}
	enrollment := &EnrollmentAdmin{config: a.config, resources: a.resources, log: a.log}
	if err := enrollment.refuseDuplicateAPIKey(ctx, keyed.provider, route.TypeID, ref.SourceID, request.AccountID, request.CommandID, secret); err != nil {
		return plan, err
	}
	snapshot.Config.Providers = &state
	command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, request.CommandID, "gui", &endpoint)
	if err != nil {
		return plan, a.candidateInvalid(request, state, err)
	}
	locator := credentialauthority.Locator{Kind: "protected_material", Path: ref.SourceID}
	accountActive := false
	for _, account := range state.Desired.Accounts {
		accountActive = accountActive || (account.ID == request.AccountID && account.Enabled && route.Enabled)
	}
	planned := false
	for i := range command.Credentials {
		target := command.Credentials[i].Target
		if target.ReferenceID != ref.ID || !accountActive {
			continue
		}
		command.Credentials[i].Replace = &credentialauthority.ReplaceSourceRequest{CommandID: string(seam.NewOpaqueID()),
			SourceID: ref.SourceID, AccountID: request.AccountID, Kind: keyed.protectedKind,
			Ownership: credentialauthority.OwnershipVendorObserver, Locator: locator}
		planned = true
	}
	if !planned && convert {
		// A disabled or unpublished account has no activation to carry the
		// source change; converting it would leave the stored key unread.
		return plan, accountError(seam.CodeConfigConflict, "account_not_active_for_conversion")
	}
	key := append([]byte(nil), secret...)
	material := a.resources.ProtectedMaterial
	// The key step is undone if the activation that carries it does not apply
	// (account_admin_key_rollback.go): the exact prior row is captured first.
	var prior credentialauthority.MaterialSnapshot
	captured := false
	plan.keySource = ref.SourceID
	plan.beforeApply = func(op context.Context) error {
		defer zeroSecret(key)
		if material == nil {
			return accountError(seam.CodeCredentialUnavailable, "account_key_store_unavailable")
		}
		snapshot, err := material.CaptureAPIKey(op, ref.SourceID)
		if err != nil {
			a.log.Error("replacement key not stored: the current stored key could not be captured for rollback", "effect", "the key replacement was refused; the old key is unchanged", "module", "credential",
				"command_id", request.CommandID, "account_id", request.AccountID, "source_id", ref.SourceID, "cause", "material_capture_failed")
			return accountError(seam.CodeCredentialUnavailable, "account_key_store_unavailable")
		}
		if err := material.PutAPIKey(op, ref.SourceID, request.AccountID, string(keyed.provider), route.TypeID, key); err != nil {
			snapshot.Wipe()
			a.log.Error("replacement key could not be stored", "effect", "the key replacement was refused; the old key is unchanged", "module", "credential", "command_id", request.CommandID,
				"account_id", request.AccountID, "source_id", ref.SourceID, "cause", "material_store_failed")
			return accountError(seam.CodeCredentialUnavailable, "account_key_store_unavailable")
		}
		prior, captured = snapshot, true
		a.log.Info("replacement key stored", "module", "credential", "receipt", true, "command_id", request.CommandID,
			"account_id", request.AccountID, "source_id", ref.SourceID, "route_instance_id", route.ID,
			"source_converted", convert, "prior_source_class", current.Class, "prior_material", snapshot.Existed(), "activation_planned", planned)
		return nil
	}
	plan.rollback = func(op context.Context) (bool, error) {
		if !captured {
			return false, nil
		}
		defer prior.Wipe()
		captured = false
		return prior.Existed(), material.RestoreAPIKey(op, prior)
	}
	plan.settle = func() {
		captured = false
		prior.Wipe()
	}
	plan.command = command
	plan.keyVerified, plan.keyCause, plan.modelCount = cause == "", cause, count
	if convert {
		plan.notices = append(plan.notices, seam.AccountNoticeSourceConverted)
	}
	return plan, nil
}
