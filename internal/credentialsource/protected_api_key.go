package credentialsource

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	OpenAIProtectedAPIKeySource    = "openai.protected-api-key.v1"
	AnthropicProtectedAPIKeySource = "anthropic.protected-api-key.v1"
	GeminiProtectedAPIKeySource    = "gemini.protected-api-key.v1"
	// OllamaProtectedAPIKeySource is the pasted-and-stored counterpart of
	// OllamaCloudKeySource (which reads one named environment variable): the
	// 2026-09-21 onboarding-api-key.v1 widening lets an operator paste an Ollama
	// cloud API key instead, verified against https://ollama.com and stored the
	// same way the OpenAI/Anthropic/Gemini keys already are.
	OllamaProtectedAPIKeySource = "ollama.protected-api-key.v1"
	// OpenAICompatProtectedAPIKeySource stores one pasted key per OpenAI-format
	// host account (RT-OPENAI-COMPAT-HTTP); two accounts never share material.
	OpenAICompatProtectedAPIKeySource = "openai-compat.protected-api-key.v1"
)

// ProtectedAPIKeyReader is implemented by CredentialReferenceAuthority's
// protected-material owner. It returns a fresh copy which the observer wipes
// after constructing the process-local HTTP handle.
type ProtectedAPIKeyReader interface {
	ReadAPIKey(context.Context, string, string, string, string) ([]byte, error)
}

type ProtectedAPIKeyObserver struct {
	Logger   *slog.Logger
	Reader   ProtectedAPIKeyReader
	SourceID string
	Provider string
	Route    string
	KindID   string
}

func (o *ProtectedAPIKeyObserver) Kind() string { return o.KindID }

func (o *ProtectedAPIKeyObserver) Resolve(ctx context.Context, source credentialauthority.SourceRecord) (credentialauthority.ObservedCredential, error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.Reader == nil || !validProviderSource(source, o.KindID) ||
		source.Locator.Kind != "protected_material" || source.Locator.Path != source.SourceID || source.Locator.EnvName != "" {
		return credentialauthority.ObservedCredential{}, providerHTTPFailure("protected_material_unavailable")
	}
	key, err := o.Reader.ReadAPIKey(ctx, source.SourceID, source.AccountID, o.Provider, o.Route)
	if err != nil {
		cause := "material_read_failed"
		legacyCause := ""
		var legacyErr *credentialauthority.LegacyMaterialError
		if errors.As(err, &legacyErr) && legacyErr != nil {
			cause, legacyCause = "saved_material_legacy_unreadable", legacyErr.Cause
		}
		switch err.Error() {
		case "protected provider material is corrupt":
			cause = "saved_material_unreadable"
		case "protected provider material unavailable":
			cause = "saved_material_missing"
		case "protected provider material identity mismatch":
			cause = "saved_material_identity_mismatch"
		}
		if o.Logger != nil {
			args := []any{"module", "credential", "source_id", source.SourceID, "account_id", source.AccountID,
				"source_kind", o.KindID, "cause_type", cause}
			if legacyCause != "" {
				args = append(args, "legacy_cause", legacyCause)
			}
			warnTransition(o.Logger, "protected-read:"+source.SourceID, cause, "protected provider API credential read failed",
				append(args, "effect", "requests through this account fail until its saved key is readable or re-entered")...)
		}
		zeroBytes(key)
		return credentialauthority.ObservedCredential{}, providerHTTPFailure(cause)
	}
	if !validProviderSecretBytes(key) {
		logProviderHold(o.Logger, source, o.KindID, "saved_material_invalid")
		zeroBytes(key)
		return credentialauthority.ObservedCredential{}, providerHTTPFailure("protected_material_unavailable")
	}
	handle := &providerHTTPHandle{provider: providerForName(o.Provider), authClass: seam.AuthClassAPIKey, token: string(key)}
	identity := append([]byte(nil), key...)
	zeroBytes(key)
	noteRecovered(o.Logger, "protected-read:"+source.SourceID, "protected provider API credential read recovered",
		"module", "credential", "source_id", source.SourceID, "account_id", source.AccountID, "source_kind", o.KindID)
	if o.Logger != nil {
		o.Logger.Debug("protected provider API credential observed", "module", "credential", "source_id", source.SourceID, "account_id", source.AccountID, "source_revision", source.Revision, "source_kind", o.KindID)
	}
	return credentialauthority.ObservedCredential{Handle: handle, EffectiveAuthClass: seam.AuthClassAPIKey, Outcome: seam.CredentialResolved,
		PrivateFingerprintInput: identity, StableIdentity: true, MutationOwner: credentialauthority.OwnershipVendorObserver}, nil
}

func providerForName(provider string) providerKind {
	switch provider {
	case "openai":
		return providerOpenAIAPI
	case "anthropic":
		return providerAnthropicAPI
	case "ollama":
		return providerOllamaCloud
	case "openai-compat":
		return providerOpenAICompat
	default:
		return providerGemini
	}
}

func validProviderSecretBytes(value []byte) bool {
	return len(value) > 0 && len(value) <= providerKeyMaxBytes
}
func zeroBytes(value []byte) {
	for i := range value {
		value[i] = 0
	}
}

var _ credentialauthority.SourceAdapter = (*ProtectedAPIKeyObserver)(nil)
