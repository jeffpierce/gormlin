package managedprocess

import (
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// signInCause extracts the credential's own closed cause from an
// ApplyCodexAuth error. Before this, every sign-in failure collapsed into
// "authentication_failed", so a Codex CLI signed in with an API key (no
// ChatGPT tokens to capture) looked like an unexplained process failure.
func signInCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.UnderlyingCause.Type != "" {
		return pointer.UnderlyingCause.Type
	}
	var auth *appserver.CapturedAuthError
	if errors.As(err, &auth) && auth != nil && auth.Cause != "" {
		return auth.Cause
	}
	return "auth_failed"
}

// signInFailure keeps the failure's code and source, adds the exact cause as
// Reason, and replaces the generic sentence with one that says what to do.
// Cleanup failures keep their own meaning.
func signInFailure(err error, cause string) error {
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "authentication_failed" {
		return err
	}
	typed.Message = signInMessage(cause)
	typed.Presentation = seam.PresentationUserAction
	typed.UnderlyingCause.Reason = cause
	return typed
}

func signInMessage(cause string) string {
	switch {
	case cause == "codex_signin_api_key":
		return "Codex on this computer is signed in with an API key, not a ChatGPT account, so the Codex (ChatGPT subscription) route has no subscription sign-in to use. " +
			"To leave the Codex CLI on its API key, sign in with ChatGPT into a separate Codex home (`CODEX_HOME=<folder> codex login`), set Gormlin's codex_home setting to that folder, and add this Codex account again in Admin. " +
			"Running plain `codex login` with ChatGPT instead replaces the CLI's API-key sign-in for all of your Codex use. To bill an API key, use the OpenAI API route. No request was sent."
	case cause == "codex_tokens_missing":
		return "Codex's saved sign-in has no ChatGPT tokens. Run `codex login` and choose Sign in with ChatGPT, then send again. No request was sent."
	case cause == "codex_api_key_with_tokens":
		return "Codex's saved sign-in holds both an API key and ChatGPT tokens, so Gormlin cannot tell which one Codex would bill. Sign Codex in again with only ChatGPT (`codex logout`, then `codex login`), then send again. No request was sent."
	case cause == "codex_signin_mode_unrecognized":
		return "Codex's saved sign-in is in a mode Gormlin does not recognize (not ChatGPT). Update Codex and run `codex login` with Sign in with ChatGPT, then send again. No request was sent."
	case cause == "codex_document_unreadable" || cause == "codex_document_unavailable" || cause == "file_missing" || cause == "file_empty":
		return "Codex has no readable ChatGPT sign-in saved for this account. Run `codex login` and choose Sign in with ChatGPT, then send again. No request was sent."
	case strings.HasPrefix(cause, "codex_token") || cause == "codex_account_claim_invalid" || cause == "token_shape" || cause == "invalid_credentials":
		return "Codex's saved ChatGPT sign-in could not be read. Run `codex login` again, then send again. No request was sent."
	case cause == "codex_account_changed" || cause == "account_mismatch" || cause == "refresh_identity_mismatch":
		return "The ChatGPT account signed in to Codex is not the one this Gormlin account was added with. Sign Codex back in to that account, or add the new account in Admin. No request was sent."
	case strings.Contains(cause, "refresh") || cause == "token_expired":
		return "Codex's ChatGPT sign-in has expired and could not be refreshed. Run `codex login` again, then send again. No request was sent."
	case cause == "permission_denied" || strings.HasPrefix(cause, "keychain"):
		return "Gormlin could not read Codex's saved sign-in (" + cause + "). Check that Gormlin may read it, then send again. No request was sent."
	}
	return "Codex could not sign in for this account (" + cause + "). No request was sent. The log line \"managed Codex sign-in could not be applied\" has the details."
}
