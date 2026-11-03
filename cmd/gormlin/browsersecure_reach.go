package main

// secureReach decides which main-frame origins a secure tab may load. The SSO
// leaf implements it from the signed-in identity's roles and the reach policy;
// the secure-tab leaf calls it at the main-frame navigation decision point and
// shows the cause on the block page and in the refusal receipt.
//
// A nil secureReach means SSO is not configured: secure tabs load any origin,
// and every secure tab creation writes a receipt naming reach=unrestricted and
// cause=sso_not_configured so the state is visible, never silent.
type secureReach interface {
	// AllowSecureNavigation reports whether a secure tab may navigate its main
	// frame to origin (scheme://host[:port], lower case). cause is a stable
	// snake_case code when allowed is false, e.g. "sso_signed_out" or
	// "origin_not_in_reach".
	AllowSecureNavigation(origin string) (allowed bool, cause string)
}
