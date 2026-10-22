package credentialsource

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AnthropicSubscriptionTokenSource holds a long-lived Claude subscription token
// in one operator-named environment variable (for example the value produced by
// `claude setup-token`). It is a second source policy for the same subscription
// route, never a replacement for the vendor credential file observer.
const AnthropicSubscriptionTokenSource = "anthropic.explicit-env-oauth-token.v1"

// AnthropicEnvTokenObserver reads exactly one explicitly named environment
// variable. It never searches ambient vendor locations, never refreshes, and
// claims no expiry, because a bare token in a variable carries none that this
// host can observe. The vendor remains the only authority on its validity.
type AnthropicEnvTokenObserver struct{ Logger *slog.Logger }

func (*AnthropicEnvTokenObserver) Kind() string { return AnthropicSubscriptionTokenSource }

func (o *AnthropicEnvTokenObserver) Resolve(ctx context.Context, source credentialauthority.SourceRecord) (credentialauthority.ObservedCredential, error) {
	logger := o.getLogger()
	fail := func(reason string) (credentialauthority.ObservedCredential, error) {
		logProviderHold(logger, source, AnthropicSubscriptionTokenSource, reason)
		return credentialauthority.ObservedCredential{}, providerHTTPFailure(reason)
	}
	if ctx == nil || ctx.Err() != nil {
		return fail("source_observation_cancelled")
	}
	if !validProviderSource(source, AnthropicSubscriptionTokenSource) || source.Locator.Kind != "environment" ||
		source.Locator.Path != "" || !validEnvName(source.Locator.EnvName) {
		return fail("explicit_observer_source_required")
	}
	token, present := os.LookupEnv(source.Locator.EnvName)
	if !present || !validProviderSecret(token) {
		return fail("credential_unavailable")
	}
	if ctx.Err() != nil {
		return fail("source_observation_cancelled")
	}
	handle := &anthropicEnvTokenHandle{token: token}
	logProviderObserved(logger, source, AnthropicSubscriptionTokenSource)
	return credentialauthority.ObservedCredential{
		Handle: handle, EffectiveAuthClass: seam.AuthClassSubscriptionOAuth,
		Outcome: seam.CredentialResolved, StableIdentity: true,
		PrivateFingerprintInput: append([]byte(nil), []byte(token)...),
		MutationOwner:           credentialauthority.OwnershipVendorObserver,
	}, nil
}

func (o *AnthropicEnvTokenObserver) getLogger() *slog.Logger {
	if o == nil {
		return nil
	}
	return o.Logger
}

// anthropicEnvTokenHandle presents the environment-held subscription token with
// the same auth class, target qualification and headers as the credential-file
// handle. It observes no expiry, so it enforces none of its own invention.
type anthropicEnvTokenHandle struct{ token string }

func (*anthropicEnvTokenHandle) ReferenceID() seam.CredentialReferenceID { return "" }
func (*anthropicEnvTokenHandle) Generation() int64                       { return 0 }
func (*anthropicEnvTokenHandle) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (*anthropicEnvTokenHandle) String() string                          { return "[redacted credential source handle]" }
func (*anthropicEnvTokenHandle) GoString() string                        { return "[redacted credential source handle]" }
func (*anthropicEnvTokenHandle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("credential handles cannot be serialized")
}

func (h *anthropicEnvTokenHandle) Apply(request *http.Request) error {
	if h == nil || request == nil || request.URL == nil || h.token == "" {
		return providerHTTPFailure("credential_handle_unavailable")
	}
	if !anthropicSubscriptionTarget(request) {
		return providerHTTPFailure("credential_target_not_qualified")
	}
	applyAnthropicSubscriptionAuth(request, h.token)
	return nil
}

var _ credentialauthority.SourceAdapter = (*AnthropicEnvTokenObserver)(nil)
var _ seam.HTTPCredentialHandle = (*anthropicEnvTokenHandle)(nil)
