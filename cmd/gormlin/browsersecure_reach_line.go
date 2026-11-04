package main

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/sso"
)

// SecureReachState is the secure tab's reach line from the identity
// authority's session (secureReachStateReporter, browsersecure_tab.go). It
// names the state and how many origins are in reach, never who is signed in.
func (r ssoReach) SecureReachState() (reach, cause, label string) {
	session := r.authority.View("").Session
	switch session.State {
	case sso.StateNotConfigured:
		return "unrestricted", sso.CauseNotConfigured, secureReachUnrestricted
	case sso.StateConfigInvalid:
		return "none", sso.CauseConfigInvalid, "Reach: none (secure browsing settings are invalid)"
	case sso.StateSignedIn:
		return "signed_in", "", fmt.Sprintf("Reach: signed in, %d sites", len(session.ReachOrigins))
	}
	cause = session.Cause
	if cause == "" {
		cause = sso.CauseSignedOut
	}
	return "none", cause, "Reach: none (signed out of SSO)"
}
