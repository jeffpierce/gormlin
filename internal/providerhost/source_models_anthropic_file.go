package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Claude sign-in half of source models. The host
// resolves the credential itself from the configured sign-in file the existing
// anthropic.vendor-oauth-observer.v1 source reads, then performs one bounded
// read-only listing of /v1/models against Anthropic's fixed official origin. No inference, no
// completion, no other endpoint, proxies and redirects disabled.
//
// Design choice (not a contract change): the listing call uses exactly the
// headers and token handling the anthropic.subscription.messages runtime route
// already uses for its requests — anthropic-version from
// internal/provider/anthropic/client.go:74, and Authorization: Bearer plus
// anthropic-beta from internal/credential/anthropic/oauth.go:190-191.
//
// The token never enters the reply, logs or diagnostics. A successful refresh
// belongs to the profile's typed session owner, including before enrollment.

const (
	sourceModelsAnthropicOrigin = "https://api.anthropic.com"
	sourceModelsAnthropicPath   = "/v1/models"
)

// AnthropicSignInLister lists Anthropic models for the Claude sign-in file this
// host already has. It takes no credential: resolving one is the host's job.
type AnthropicSignInLister func(ctx context.Context) ([]seam.ProviderModel, error)

// signInListingError carries a closed reply cause plus the host-side cause name
// for the debug log. Its text is a cause name, never provider text and never
// credential material.
type signInListingError struct {
	cause  seam.SourceModelsCause
	detail string
}

func (e *signInListingError) Error() string { return e.detail }

func signInFailure(cause seam.SourceModelsCause, detail string) error {
	return &signInListingError{cause: cause, detail: detail}
}

// listSignInFile resolves the configured Claude sign-in file inside the host and
// lists Anthropic's models with it. The debug line carries the operation, the
// source, the decided state and cause, and the timing — never a token and never
// the sign-in path.
func (c *SourceModelsCommand) listSignInFile(ctx context.Context, request seam.SourceModelsRequest) ([]seam.ProviderModel, seam.SourceModelsCause) {
	if c.signIn == nil {
		return nil, seam.SourceModelsCauseUnsupported
	}
	started := c.now()
	models, err := c.signIn(ctx)
	var cause seam.SourceModelsCause
	detail := ""
	if err != nil {
		cause = sourceModelsCause(ctx, err)
		var signIn *signInListingError
		if errors.As(err, &signIn) {
			detail = signIn.detail
		}
		models = nil
	}
	c.log.Debug("source models sign-in listing", "module", "providerhost",
		"operation_id", string(request.CommandID), "source_id", request.SourceID,
		"provider", string(request.Provider), "kind", string(request.Kind),
		"endpoint", sourceModelsAnthropicOrigin+sourceModelsAnthropicPath,
		"state", sourceModelsState(cause == ""), "cause_type", string(cause),
		"detail", detail, "models", len(models), "duration_ms", c.now().Sub(started).Milliseconds())
	if cause != "" {
		return nil, cause
	}
	return models, ""
}

// claudeSignInLister reads the configured sign-in path for each call. It holds
// no credential and no cached path between calls: the command is stateless.
type claudeSignInLister struct {
	authority *config.Authority
	now       func() time.Time
	sessions  *credentialauthority.OAuthBundleStore
	logger    *slog.Logger
}

// WithClaudeSignInFile wires the configured sign-in file to onboardingkey's
// bounded Anthropic listing pipe. The account arm uses that same pipe with its
// exact active credential lease. A nil authority leaves this source unsupported.
func WithClaudeSignInFile(authority *config.Authority, sessions ...*credentialauthority.OAuthBundleStore) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c == nil || authority == nil {
			return
		}
		lister := &claudeSignInLister{authority: authority, now: c.now, logger: c.log}
		if len(sessions) > 0 {
			lister.sessions = sessions[0]
		}
		c.signIn = lister.list
	}
}

// list resolves the token and performs the one bounded listing command.
func (l *claudeSignInLister) list(ctx context.Context) ([]seam.ProviderModel, error) {
	if l.authority == nil {
		return nil, signInFailure(seam.SourceModelsCauseUnsupported, "signin_path_unconfigured")
	}
	snapshot, err := l.authority.Read(ctx)
	if err != nil {
		return nil, signInFailure(seam.SourceModelsCauseUnsupported, "signin_config_unavailable")
	}
	token, cause, detail := credentialsource.ObserveDiscoveredClaudeSession(ctx, snapshot.Config.ClaudeCredentialsPath, l.now(), l.sessions, l.logger)
	if cause != "" {
		return nil, signInFailure(signInCredentialCause(cause), string(cause)+":"+detail)
	}
	models, listErr := onboardingkey.ListProviderModels(ctx, seam.APIKeyProviderAnthropicSubscriptionToken, token)
	token = ""
	if listErr != nil {
		return nil, listErr
	}
	return models, nil
}

// signInCredentialCause maps an in-process sign-in observation onto the closed
// reply vocabulary. A missing file or missing record is credential-absent; an
// expired token is credential-rejected, because the credential exists and this
// listing would not be accepted with it. No raw error reaches the reply.
func signInCredentialCause(cause credentialsource.AnthropicSignInCause) seam.SourceModelsCause {
	switch cause {
	case credentialsource.AnthropicSignInPathUnfit,
		credentialsource.AnthropicSignInFileMissing,
		credentialsource.AnthropicSignInNoRecord:
		return seam.SourceModelsCauseCredentialAbsent
	case credentialsource.AnthropicSignInFileUnreadable:
		return seam.SourceModelsCauseCredentialUnreadable
	case credentialsource.AnthropicSignInExpired, credentialsource.AnthropicSignInRefreshFailed:
		return seam.SourceModelsCauseCredentialRejected
	default:
		return seam.SourceModelsCauseProviderUnavailable
	}
}
