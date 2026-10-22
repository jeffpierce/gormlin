package credentialsource

import (
	"context"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// observeAtActivation looks at the sign-in file a Codex source reads whenever
// its route is prepared (startup, any provider change, route recovery) and
// records what the file holds: no login yet, a login that is not ChatGPT, or
// which ChatGPT login (by fingerprint). That is how a Codex CLI re-login to
// another ChatGPT account is noticed after a restart, before any turn runs.
//
// It never fails the activation. An account that is not signed in yet must
// still be enrolled and published so Admin's Sign in can reach it; its state
// is reported on the account instead. The token is read, parsed and cleared;
// nothing from it is kept but the fingerprint.
func (o *CodexObserver) observeAtActivation(ctx context.Context, source credentialauthority.SourceRecord) {
	if o == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	obs := CodexLoginObservation{SourceID: source.SourceID, AccountID: source.AccountID,
		SignInHome: filepath.Dir(source.Locator.Path), Stage: codexObserveActivation, At: time.Now().UTC()}
	data, err := readCredentialSnapshot(withCredentialReadLogContext(ctx, o.Logger, source.SourceID), source.Locator.Path)
	if err != nil {
		obs.State, obs.Cause = CodexSignInUnreadable, readCause(err)
		if obs.Cause == credentialReadFileMissing || obs.Cause == credentialReadFileEmpty {
			obs.State = CodexSignInMissing
		}
	} else {
		_, vendor, _, parseErr := parseCodexDocument(data)
		clear(data)
		switch {
		case parseErr == nil:
			obs.State, obs.LoginFP = CodexSignInChatGPT, codexVendorFingerprint(vendor)
		case parseErr.Error() == "codex_document_unavailable" || parseErr.Error() == "codex_signin_api_key":
			obs.State, obs.Cause = CodexSignInNotChatGPT, parseErr.Error()
		default:
			obs.State, obs.Cause = CodexSignInUnreadable, boundedReason(parseErr.Error())
		}
	}
	if o.Logger != nil {
		o.Logger.Info("codex sign-in observed at activation", "module", "credential", "source_id", source.SourceID,
			"account_id", source.AccountID, "source_revision", source.Revision, "sign_in_home", obs.SignInHome,
			"sign_in_state", obs.State, "cause", obs.Cause, "vendor_account_fp", obs.LoginFP)
	}
	recordCodexLogin(o.Logger, o.Logins, obs)
}
