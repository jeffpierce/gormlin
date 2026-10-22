package credentialsource

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// anthropicObserverHandle presents Claude's current subscription token. It
// holds only the enrolled path, re-reads the selected sign-in store at each use,
// and refreshes the OAuth record when needed before signing the request.
//
// There is deliberately no cache. One bounded read of a small local file per
// outbound request is cheaper than any staleness this could introduce, and it
// makes "the token that was sent is the token on disk" true by construction.
//
// Identity/generation are intentionally unset on the source-local handle. Only
// CredentialReferenceAuthority may wrap it with a committed reference/generation.
type anthropicObserverHandle struct {
	path      string
	sourceID  string
	accountID string
	now       func() time.Time
	logger    *slog.Logger
}

type anthropicAccountLogContextKey struct{}

func anthropicAccountLogID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(anthropicAccountLogContextKey{}).(string)
	return value
}

func (*anthropicObserverHandle) ReferenceID() seam.CredentialReferenceID { return "" }
func (*anthropicObserverHandle) Generation() int64                       { return 0 }
func (*anthropicObserverHandle) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (*anthropicObserverHandle) String() string                          { return "[redacted credential source handle]" }
func (*anthropicObserverHandle) GoString() string                        { return "[redacted credential source handle]" }
func (*anthropicObserverHandle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("credential handles cannot be serialized")
}

func (h *anthropicObserverHandle) clock() time.Time {
	if h != nil && h.now != nil {
		return h.now()
	}
	return time.Now()
}

// Apply resolves the current token from the enrolled sign-in source and signs this one
// request with it. The token exists only in this frame: it reaches the request
// header and nothing else - no log line, no receipt, no error message.
func (h *anthropicObserverHandle) Apply(request *http.Request) error {
	if h == nil || request == nil || request.URL == nil || h.path == "" {
		return observerFailure("credential_handle_unavailable")
	}
	if !anthropicSubscriptionTarget(request) {
		return observerFailure("credential_target_not_qualified")
	}
	ctx := request.Context()
	ctx = withCredentialReadLogContext(ctx, h.logger, h.sourceID)
	ctx = context.WithValue(ctx, anthropicAccountLogContextKey{}, h.accountID)
	token, cause, readCause := observeAnthropicSignIn(ctx, h.path, h.clock(), anthropicUseSkew)
	h.logUse(cause, readCause)
	if cause != "" {
		return anthropicUseFailureWithReadCause(cause, readCause)
	}
	applyAnthropicSubscriptionAuth(request, token)
	token = ""
	return nil
}

// logUse records the observed sign-in state for this request. Never the path, never
// the token, never the file's bytes.
func (h *anthropicObserverHandle) logUse(cause AnthropicSignInCause, readCause string) {
	if h == nil || h.logger == nil {
		return
	}
	state, unavailable := "present", false
	switch cause {
	case "":
	case AnthropicSignInFileMissing:
		state, unavailable = "missing", true
	case AnthropicSignInFileUnreadable:
		state, unavailable = "unreadable:"+readCause, true
	case AnthropicSignInExpired:
		state, unavailable = "expired", true
	case AnthropicSignInRefreshFailed:
		state, unavailable = "refresh_failed", true
	case AnthropicSignInCancelled:
		state = "cancelled"
	case AnthropicSignInNoRecord:
		state, unavailable = "no_record", true
	default:
		state, unavailable = "unreadable:"+string(cause), true
	}
	args := []any{"module", "credential", "source_kind", AnthropicVendorObserver,
		"source_id", h.sourceID, "account_id", h.accountID, "resolution", "at_use",
		"sign_in_state", state, "cause_type", string(cause)}
	if cause == AnthropicSignInFileUnreadable || cause == AnthropicSignInRefreshFailed {
		args = append(args, "read_cause", readCause)
	}
	if unavailable {
		// This makes exactly this provider's routes unavailable, so it is a warning
		// available without debug enabled.
		h.logger.Warn("Claude sign-in is not usable for this request", args...)
		return
	}
	h.logger.Debug("Claude sign-in resolved for this request", args...)
}

// anthropicUseFailure maps a use-time observation onto the two bounded causes the
// credential authority carries across the handle seam
// (credentialauthority.CauseCredentialAbsent / CauseCredentialRejected). A
// missing, unreadable or recordless sign-in source is absent; an expired token is rejected,
// because the credential exists and the vendor would not accept it - the same
// distinction providerhost/source_models_anthropic_file.go already draws for the
// model listing. Only this provider's routes see it; nothing else is held.
func anthropicUseFailure(cause AnthropicSignInCause) error {
	return anthropicUseFailureWithReadCause(cause, "")
}

func anthropicUseFailureWithReadCause(cause AnthropicSignInCause, readCause string) error {
	if cause == AnthropicSignInCancelled {
		// Registry classification for ERR-CANCELLED (internal/seam/errors.go
		// codeDefaults). Cancellation is not evidence about the file, so it does not
		// borrow either of the two causes below.
		return seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCredential,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "The request was cancelled before its credential was read.",
			UnderlyingCause: seam.UnderlyingCause{Source: "credentialsource.anthropic", Type: string(cause)}}
	}
	kind, code := credentialauthority.CauseCredentialAbsent, seam.CodeCredentialUnavailable
	message := "The Claude sign-in could not be read."
	if cause == AnthropicSignInFileMissing {
		message = "No Claude sign-in was found. Sign in to Claude Code."
	} else if cause == AnthropicSignInFileUnreadable {
		if !knownCredentialReadCause(readCause) {
			readCause = credentialReadPlatformUnavailable
		}
		message = "The Claude sign-in could not be read (" + readCause + ")."
	} else if cause == AnthropicSignInNoRecord {
		message = "The Claude sign-in has no usable subscription sign-in record."
	}
	if cause == AnthropicSignInExpired {
		kind, code = credentialauthority.CauseCredentialRejected, seam.CodeAuthRejected
		message = "The Claude sign-in credential has expired. Sign in again with the Claude application."
	} else if cause == AnthropicSignInRefreshFailed {
		kind, code = credentialauthority.CauseCredentialRejected, seam.CodeAuthRejected
		detail := readCause
		if !safeOAuthCode.MatchString(detail) && !safeOAuthDiagnostic.MatchString(detail) {
			// Refresh diagnostics are produced from closed HTTP status/code fields.
			detail = "refresh_failed"
		}
		message = "The Claude sign-in expired and could not be refreshed (" + detail + "). Sign in again."
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "credentialsource.anthropic", Type: kind}}
}

// anthropicSubscriptionTarget qualifies the direct subscription Messages turn
// and its read-only model inventory. Other hosts/protocols require a separately
// qualified route binding. Every subscription source shares this definition.
func anthropicSubscriptionTarget(request *http.Request) bool {
	url := request.URL
	return url.Scheme == "https" && strings.EqualFold(url.Host, "api.anthropic.com") &&
		url.User == nil && url.Opaque == "" && url.RawQuery == "" && url.Fragment == "" &&
		((url.Path == "/v1/messages" && url.EscapedPath() == "/v1/messages" && request.Method == http.MethodPost) ||
			(url.Path == "/v1/models" && url.EscapedPath() == "/v1/models" && request.Method == http.MethodGet))
}

// applyAnthropicSubscriptionAuth is the single definition of the subscription
// authorization presented to the vendor, so an environment-held token reaches
// api.anthropic.com exactly as the observed credential file's token does.
func applyAnthropicSubscriptionAuth(request *http.Request, token string) {
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("anthropic-beta", "oauth-2025-04-20")
}

var _ seam.HTTPCredentialHandle = (*anthropicObserverHandle)(nil)
