package credentialsource

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexCredential retains the enrolled locator and account identity only.
// Token bytes are read at process use and never cached across activations.
type codexCredential struct {
	path, accountID, sourceID string
	refresh                   func(context.Context, string, string) error
	refreshExecutable         func(context.Context, string, string, string) error
	expectedVendorAccountID   string
	logger                    *slog.Logger
	logins                    CodexLoginRecords
}

func (c *codexCredential) ReferenceID() seam.CredentialReferenceID { return "" }
func (c *codexCredential) Generation() int64                       { return 0 }
func (c *codexCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (c *codexCredential) Env() []string                           { return []string{} }
func (c *codexCredential) SourceIdentity() string {
	if c == nil {
		return ""
	}
	return c.sourceID
}

// Gormlin account identity selects the source; vendor identity is read from that
// exact source at use. An optional explicitly observed vendor expectation is
// compared, never synthesized from the Gormlin account/catalog identifier.
func (c *codexCredential) ApplyCodexAuth(ctx context.Context, target seam.CodexAuthTarget) error {
	if c == nil || target == nil || c.path == "" || c.accountID == "" || c.sourceID == "" {
		return codexFailure("codex_auth_target_unavailable")
	}
	if ctx == nil || ctx.Err() != nil {
		return codexFailure("codex_auth_cancelled")
	}
	token, vendorAccount, expires, err := c.readLoginAtUse(ctx, c.expectedVendorAccountID)
	if err != nil {
		return err
	}
	c.observeVendorIdentity(vendorAccount, expires)
	// Capture this process/attempt's actual vendor identity for refresh. A new
	// process rereads the selected file; a live process never changes payer.
	selectedVendorAccount := vendorAccount
	refreshGate := make(chan struct{}, 1)
	lastIssuedToken := token
	refresh := func(ctx context.Context, previousAccount string) (string, string, string, error) {
		if ctx == nil {
			return "", "", "", codexFailure("codex_auth_cancelled")
		}
		select {
		case refreshGate <- struct{}{}:
		case <-ctx.Done():
			return "", "", "", codexFailure("codex_auth_cancelled")
		}
		defer func() { <-refreshGate }()
		if previousAccount != "" && previousAccount != selectedVendorAccount {
			return "", "", "", codexFailure("codex_account_changed")
		}
		freshToken, freshAccount, freshExpiry, readErr := c.readLoginAtUse(ctx, selectedVendorAccount)
		if readErr != nil {
			var typed seam.TypedError
			if errors.As(readErr, &typed) && typed.UnderlyingCause.Type == "codex_account_changed" {
				return "", "", "", readErr
			}
		} else if freshToken != lastIssuedToken && freshExpiry.After(time.Now()) {
			lastIssuedToken = freshToken
			return freshToken, freshAccount, "", nil
		}
		if err := c.refreshSelectedLogin(ctx, target, selectedVendorAccount); err != nil {
			return "", "", "", err
		}
		freshToken, freshAccount, freshExpiry, err := c.readLoginAtUse(ctx, selectedVendorAccount)
		if err != nil {
			return "", "", "", err
		}
		if !freshExpiry.After(time.Now()) {
			return "", "", "", codexFailure("codex_auth_refresh_unqualified")
		}
		lastIssuedToken = freshToken
		return freshToken, freshAccount, "", nil
	}
	if err := target.SetTokenRefresher(refresh); err != nil {
		return normalizeCodexTarget(err)
	}
	// Renew an already expired selected source before external login. Future
	// near-expiry tokens pass; the server protocol owns subsequent renewal.
	if !expires.After(time.Now()) {
		freshToken, freshAccount, _, refreshErr := refresh(ctx, selectedVendorAccount)
		if refreshErr != nil {
			return refreshErr
		}
		token = freshToken
		_ = freshAccount
	}
	if err := target.ApplyChatGPTAuth(ctx, token, selectedVendorAccount); err != nil {
		return normalizeCodexTarget(err)
	}
	return nil
}

func normalizeCodexTarget(err error) error {
	if typed, ok := boundedTargetTypedError(err); ok {
		return typed
	}
	return codexFailure("codex_auth_target_failed")
}

var allowedCodexAuthCauses = map[string]struct{}{
	"invalid": {}, "invalid_home": {}, "home_mismatch": {},
	"experimental_api_required": {}, "closed": {}, "duplicate_gate": {},
	"duplicate_authentication": {}, "invalid_context": {},
	"invalid_credentials": {}, "token_expired": {}, "token_shape": {},
	"rpc_failure": {}, "login_shape": {}, "account_shape": {},
	"account_mismatch": {}, "token_refresh_required": {},
	"auth_invalidated": {}, "auth_failed": {}, "method_refused": {},
	"not_authenticated": {}, "canceled": {}, "process_closed": {},
	"refresh_identity_mismatch": {}, "refresh_unavailable": {},
	"refresh_environment_failed": {}, "refresh_random_failed": {},
	"refresh_child_start_failed": {}, "refresh_rpc_failed": {}, "refresh_child_close_failed": {},
}

func boundedTargetTypedError(err error) (seam.TypedError, bool) {
	var value seam.TypedError
	if errors.As(err, &value) {
		return normalizeCodexTargetError(value)
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return normalizeCodexTargetError(*pointer)
	}
	return seam.TypedError{}, false
}

func normalizeCodexTargetError(err seam.TypedError) (seam.TypedError, bool) {
	if err.UnderlyingCause.Source != "provider.codex.auth" {
		return seam.TypedError{}, false
	}
	cause := err.UnderlyingCause.Type
	if _, ok := allowedCodexAuthCauses[cause]; !ok {
		return seam.TypedError{}, false
	}
	return seam.TypedError{
		Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message: "Codex protocol authentication could not complete. No alternate credential was selected.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.auth", Type: cause,
			ProviderStatus: err.UnderlyingCause.ProviderStatus, CauseChain: append([]string(nil), err.UnderlyingCause.CauseChain...)},
	}, true
}

func (c *codexCredential) String() string   { return "credentialsource.codexCredential{redacted}" }
func (c *codexCredential) GoString() string { return c.String() }
func (c *codexCredential) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ReferenceID string         `json:"reference_id"`
		Generation  int64          `json:"generation"`
		AuthClass   seam.AuthClass `json:"auth_class"`
		Source      string         `json:"source"`
	}{string(c.ReferenceID()), c.Generation(), c.AuthClass(), c.SourceIdentity()})
}

var _ seam.CodexProtocolCredential = (*codexCredential)(nil)
