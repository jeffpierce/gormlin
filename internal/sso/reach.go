package sso

import "strings"

// Stable causes (contract): the refusals shown to the operator and the agent,
// and the reasons an origin is allowed. CauseNotConfigured is the one allowed
// cause the secure tab reports as unrestricted reach.
const (
	CauseSignedOut      = "sso_signed_out"
	CauseNotInReach     = "origin_not_in_reach"
	CauseConfigInvalid  = "sso_config_invalid"
	CauseNotConfigured  = "sso_not_configured"
	CauseIdPOrigin      = "idp_origin"
	CauseSignInCallback = "sign_in_callback"
	CauseInReach        = "in_reach"
)

// Rule names the row of the decision table that decided, in the
// sso.reach.decision receipt.
const (
	RuleConfigInvalid  = "config_invalid"
	RuleNotConfigured  = "not_configured"
	RuleOriginInvalid  = "origin_invalid"
	RuleSignInCallback = "sign_in_callback"
	RuleIdPOrigin      = "idp_origin"
	RuleSignedOut      = "signed_out"
	RuleInReach        = "in_reach"
	RuleNotInReach     = "not_in_reach"
)

// Decision is one reach answer. Cause is its stable code: why the origin is
// refused, or why it is allowed.
type Decision struct {
	Allowed bool
	Cause   string
	Rule    string
}

// entraOrigin is Microsoft Entra ID's sign-in host, reachable whenever the
// issuer is an Entra issuer so its own redirects work.
const entraOrigin = "https://login.microsoftonline.com"

var entraHosts = map[string]bool{"login.microsoftonline.com": true, "sts.windows.net": true}

type reachInput struct {
	policy    Policy
	policyErr error
	origin    string
	callbacks []Origin // live redirect listeners
	idp       []Origin
	signedIn  bool
	roles     []string
}

// decide is the reach table, first match wins:
//
//  1. settings invalid                      -> deny  sso_config_invalid
//  2. SSO not configured                    -> allow sso_not_configured (unrestricted)
//  3. origin is not a valid origin          -> deny  sso_signed_out, or origin_not_in_reach when signed in
//  4. a live sign-in redirect listener      -> allow sign_in_callback
//  5. an identity provider origin           -> allow idp_origin, in every state
//  6. signed out, restoring or expired      -> deny  sso_signed_out
//  7. in the union of the roles' origins    -> allow in_reach
//  8. anything else                         -> deny  origin_not_in_reach
func decide(in reachInput) Decision {
	if in.policyErr != nil {
		return Decision{Cause: CauseConfigInvalid, Rule: RuleConfigInvalid}
	}
	if !in.policy.Configured() {
		return Decision{Allowed: true, Cause: CauseNotConfigured, Rule: RuleNotConfigured}
	}
	origin, err := ParseOrigin(in.origin)
	if err != nil {
		if in.signedIn {
			return Decision{Cause: CauseNotInReach, Rule: RuleOriginInvalid}
		}
		return Decision{Cause: CauseSignedOut, Rule: RuleOriginInvalid}
	}
	for _, o := range in.callbacks {
		if o == origin {
			return Decision{Allowed: true, Cause: CauseSignInCallback, Rule: RuleSignInCallback}
		}
	}
	for _, o := range in.idp {
		if o == origin {
			return Decision{Allowed: true, Cause: CauseIdPOrigin, Rule: RuleIdPOrigin}
		}
	}
	if !in.signedIn {
		return Decision{Cause: CauseSignedOut, Rule: RuleSignedOut}
	}
	for _, o := range in.policy.Origins(in.roles) {
		if o == origin {
			return Decision{Allowed: true, Cause: CauseInReach, Rule: RuleInReach}
		}
	}
	return Decision{Cause: CauseNotInReach, Rule: RuleNotInReach}
}

// idpOrigins are the provider's own origins: the issuer's, the authorization
// endpoint's once discovered, and Entra's sign-in host for an Entra issuer.
func idpOrigins(p Policy, authorizationEndpoint string) []Origin {
	var out []Origin
	issuer, err := OriginOf(p.issuer)
	if err == nil {
		out = append(out, issuer)
		if _, host, _ := strings.Cut(issuer.String(), "://"); entraHosts[host] {
			entra, _ := ParseOrigin(entraOrigin)
			out = append(out, entra)
		}
	}
	if authorizationEndpoint != "" {
		if o, err := OriginOf(authorizationEndpoint); err == nil {
			out = append(out, o)
		}
	}
	return out
}

// Decide answers whether a secure tab may load origin now. It reads the
// settings on every call, so Admin and hand edits apply to the next decision.
func (a *Authority) Decide(origin string) Decision {
	policy, perr := a.Policy()
	in := reachInput{policy: policy, policyErr: perr, origin: origin}
	subject := ""
	a.mu.Lock()
	for l := range a.loops {
		in.callbacks = append(in.callbacks, l.origin)
	}
	if perr == nil && policy.Configured() {
		authorization := ""
		if entry := a.providers[policy.issuer]; entry != nil {
			authorization = entry.authorization
		}
		in.idp = idpOrigins(policy, authorization)
	}
	stale := false
	if s := a.session; s != nil && s.issuer == policy.issuer && s.clientID == policy.clientID && a.now().Before(s.claims.Expiry) {
		in.signedIn, in.roles, subject = true, s.claims.Roles, s.subject
	} else if s != nil && perr == nil && (s.issuer != policy.issuer || s.clientID != policy.clientID) {
		stale = true
	}
	a.mu.Unlock()
	if stale {
		// The settings name another provider than the session's: end it now, as a save in Admin would, so what it
		// opened is retired too. The store's refresh normally does this first.
		go a.policyRefreshed()
	}
	d := decide(in)
	logged := "invalid"
	if o, err := ParseOrigin(origin); err == nil {
		logged = o.String()
	}
	a.log.Debug("sso.reach.decision", "receipt", true, "origin", logged, "allowed", d.Allowed, "cause", d.Cause,
		"rule", d.Rule, "signed_in", in.signedIn, "subject", subject, "config_error", perr != nil)
	return d
}
