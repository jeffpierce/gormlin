package main

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/sso"
)

// SecureReachState is the secure tab's reach line from the identity
// authority's session (secureReachStateReporter, browsersecure_tab.go). It
// names the state and how many origins are in reach, never who is signed in.
// Each state's words follow what the reach gate allows in it (internal/sso
// reach.go): sign-in pages in every configured state, role sites only while
// a session is live.
func (r ssoReach) SecureReachState() (reach, cause, label string) {
	session := r.authority.View("").Session
	cause = session.Cause
	if cause == "" {
		cause = sso.CauseSignedOut
	}
	// A session that is still live keeps its reach while a new sign-in runs.
	live := session.ExpiresAt != "" && session.Cause != sso.CauseSessionExpired
	switch {
	case session.State == sso.StateNotConfigured:
		return "unrestricted", sso.CauseNotConfigured, secureReachUnrestricted
	case session.State == sso.StateConfigInvalid:
		return "none", sso.CauseConfigInvalid, "Reach: none (secure browsing settings are invalid)"
	case session.State == sso.StateSignedIn:
		return "signed_in", "", "Reach: signed in, " + siteCount(len(session.ReachOrigins))
	case session.State == sso.StateSigningIn && live:
		return "signed_in", "", "Reach: signed in, " + siteCount(len(session.ReachOrigins)) + "; signing in again"
	case session.State == sso.StateSigningIn:
		return "sign_in_only", cause, "Reach: sign-in pages only (signing in to SSO)"
	case session.State == sso.StateRestoring:
		return "sign_in_only", cause, "Reach: sign-in pages only (restoring your SSO sign-in)"
	case session.Cause == sso.CauseSessionExpired:
		return "sign_in_only", cause, "Reach: sign-in pages only (SSO sign-in expired)"
	}
	return "sign_in_only", cause, "Reach: sign-in pages only (signed out of SSO)"
}

// siteCount is "1 site" or "N sites".
func siteCount(n int) string {
	if n == 1 {
		return "1 site"
	}
	return strconv.Itoa(n) + " sites"
}
