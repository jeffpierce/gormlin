package credentialsource

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AnthropicSubscriptionProtectedTokenSource is the pasted-and-stored
// counterpart of AnthropicSubscriptionTokenSource (which reads one named
// environment variable): the 2026-09-21 onboarding-api-key.v1 widening lets an
// operator paste a `claude setup-token` value instead, verified with the same
// headers the subscription route uses and stored as protected material rather
// than a native credential file.
//
// This observer is a ready-to-select source kind. Which route/no-name request
// resolves to it is a route-resolution decision owned by enrollment_route.go,
// not by this file: contracts/catalog/provider-native-enrollment.v1.md's
// subscription route already has an established default (the native Claude CLI
// credential file, read with no environment name) that this file must not
// silently reinterpret.
const AnthropicSubscriptionProtectedTokenSource = "anthropic.subscription-protected-token.v1"

// AnthropicSubscriptionProtectedTokenObserver reads a pasted setup-token from
// protected material and presents it with the subscription route's own auth
// class and headers (Bearer plus anthropic-beta), never AuthClassAPIKey: a
// setup-token is a subscription credential, not an API key.
type AnthropicSubscriptionProtectedTokenObserver struct {
	Logger *slog.Logger
	Reader ProtectedAPIKeyReader
}

func (o *AnthropicSubscriptionProtectedTokenObserver) Kind() string {
	return AnthropicSubscriptionProtectedTokenSource
}

func (o *AnthropicSubscriptionProtectedTokenObserver) Resolve(ctx context.Context, source credentialauthority.SourceRecord) (credentialauthority.ObservedCredential, error) {
	if ctx == nil || ctx.Err() != nil || o == nil || o.Reader == nil ||
		!validProviderSource(source, AnthropicSubscriptionProtectedTokenSource) ||
		source.Locator.Kind != "protected_material" || source.Locator.Path != source.SourceID || source.Locator.EnvName != "" {
		return credentialauthority.ObservedCredential{}, providerHTTPFailure("protected_material_unavailable")
	}
	// The material store binds each protected payload to source, account, provider
	// and route type (internal/credentialauthority/material.go:82, :155). These are
	// the exact coordinates Verify stored: the onboarding provider value, not the
	// bare vendor name, and the subscription route type, not this source kind.
	token, err := o.Reader.ReadAPIKey(ctx, source.SourceID, source.AccountID,
		string(seam.APIKeyProviderAnthropicSubscriptionToken), providerconfig.RouteTypeAnthropicSubscriptionMessages)
	if err != nil || !validProviderSecretBytes(token) {
		zeroBytes(token)
		return credentialauthority.ObservedCredential{}, providerHTTPFailure("protected_material_unavailable")
	}
	handle := &anthropicSubscriptionProtectedHandle{token: string(token)}
	identity := append([]byte(nil), token...)
	zeroBytes(token)
	if o.Logger != nil {
		o.Logger.Debug("protected anthropic subscription token observed", "module", "credential",
			"source_id", source.SourceID, "account_id", source.AccountID, "source_revision", source.Revision,
			"source_kind", AnthropicSubscriptionProtectedTokenSource)
	}
	return credentialauthority.ObservedCredential{Handle: handle, EffectiveAuthClass: seam.AuthClassSubscriptionOAuth,
		Outcome: seam.CredentialResolved, PrivateFingerprintInput: identity, StableIdentity: true,
		MutationOwner: credentialauthority.OwnershipVendorObserver}, nil
}

// anthropicSubscriptionProtectedHandle presents the protected-material token
// with the same target qualification and headers as the credential-file and
// environment-variable handles for this route, so all three sources sign an
// identical request.
type anthropicSubscriptionProtectedHandle struct{ token string }

func (*anthropicSubscriptionProtectedHandle) ReferenceID() seam.CredentialReferenceID { return "" }
func (*anthropicSubscriptionProtectedHandle) Generation() int64                       { return 0 }
func (*anthropicSubscriptionProtectedHandle) AuthClass() seam.AuthClass {
	return seam.AuthClassSubscriptionOAuth
}
func (*anthropicSubscriptionProtectedHandle) String() string {
	return "[redacted credential source handle]"
}
func (*anthropicSubscriptionProtectedHandle) GoString() string {
	return "[redacted credential source handle]"
}
func (*anthropicSubscriptionProtectedHandle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("credential handles cannot be serialized")
}

func (h *anthropicSubscriptionProtectedHandle) Apply(request *http.Request) error {
	if h == nil || request == nil || request.URL == nil || h.token == "" {
		return providerHTTPFailure("credential_handle_unavailable")
	}
	if !anthropicSubscriptionTarget(request) {
		return providerHTTPFailure("credential_target_not_qualified")
	}
	applyAnthropicSubscriptionAuth(request, h.token)
	return nil
}

var _ credentialauthority.SourceAdapter = (*AnthropicSubscriptionProtectedTokenObserver)(nil)
var _ seam.HTTPCredentialHandle = (*anthropicSubscriptionProtectedHandle)(nil)
