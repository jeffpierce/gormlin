// Package sso is Gormlin's one identity authority: an OpenID Connect sign-in
// (authorization code + PKCE through a loopback redirect) whose validated ID
// token says who is signed in and which roles they hold. The secure browser's
// reach gate reads it first; AI accounts and normal-browsing auto-login read
// the same authority later. See README.md for the flow, the decision table and
// the receipts.
package sso

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Scopes are fixed: an ID token with profile claims, and a refresh token.
const Scopes = "openid profile offline_access"

const (
	maxRoles          = 64
	maxOriginsPerRole = 256
	maxRoleRunes      = 120
	maxClientIDRunes  = 256
	maxIssuerBytes    = 512
)

// Settings is the secure_browsing section of settings.json and the Admin wire
// shape. It is untrusted input until ParseSettings turns it into a Policy.
type Settings struct {
	SSO   SSOSettings `json:"sso"`
	Reach []ReachRule `json:"reach"`
}

// SSOSettings names the identity provider. Both empty: SSO is not configured.
type SSOSettings struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
}

// ReachRule lists the origins a role may reach in a secure tab.
type ReachRule struct {
	Role    string   `json:"role"`
	Origins []string `json:"origins"`
}

// Policy is validated Settings. Its fields are unexported so only
// ParseSettings can build one, and a Policy never holds an invalid value.
type Policy struct {
	issuer   string // exact issuer; the ID token's iss must equal it
	clientID string
	roles    []string            // reach rule order
	reach    map[string][]Origin // role -> origins
}

// Configured reports whether an issuer and client ID are set.
func (p Policy) Configured() bool { return p.issuer != "" }
func (p Policy) Issuer() string   { return p.issuer }
func (p Policy) ClientID() string { return p.clientID }

// Origins returns the union of the origins of roles, in rule order.
func (p Policy) Origins(roles []string) []Origin {
	var out []Origin
	seen := map[Origin]bool{}
	for _, role := range p.roles {
		if !containsString(roles, role) {
			continue
		}
		for _, o := range p.reach[role] {
			if !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	return out
}

// Settings returns the canonical form: what Save writes and Admin shows.
func (p Policy) Settings() Settings {
	s := Settings{SSO: SSOSettings{Issuer: p.issuer, ClientID: p.clientID}, Reach: []ReachRule{}}
	for _, role := range p.roles {
		rule := ReachRule{Role: role, Origins: []string{}}
		for _, o := range p.reach[role] {
			rule.Origins = append(rule.Origins, o.String())
		}
		s.Reach = append(s.Reach, rule)
	}
	return s
}

// ParseSettings is the config boundary. The error names the exact cause.
func ParseSettings(s Settings) (Policy, error) {
	p := Policy{reach: map[string][]Origin{}}
	if s.SSO.Issuer != "" || s.SSO.ClientID != "" {
		if s.SSO.Issuer == "" || s.SSO.ClientID == "" {
			return Policy{}, fmt.Errorf("sso needs both an issuer and a client ID, or neither")
		}
		if err := validIssuer(s.SSO.Issuer); err != nil {
			return Policy{}, err
		}
		if err := validClientID(s.SSO.ClientID); err != nil {
			return Policy{}, err
		}
		p.issuer, p.clientID = s.SSO.Issuer, s.SSO.ClientID
	}
	if len(s.Reach) > maxRoles {
		return Policy{}, fmt.Errorf("reach has %d roles; at most %d are allowed", len(s.Reach), maxRoles)
	}
	for i, rule := range s.Reach {
		if err := validRole(rule.Role); err != nil {
			return Policy{}, fmt.Errorf("reach rule %d: %w", i+1, err)
		}
		if _, dup := p.reach[rule.Role]; dup {
			return Policy{}, fmt.Errorf("reach rule %d: role %q is listed twice; put all its origins in one rule", i+1, rule.Role)
		}
		if len(rule.Origins) == 0 || len(rule.Origins) > maxOriginsPerRole {
			return Policy{}, fmt.Errorf("reach rule %d (role %q): needs 1-%d origins, has %d", i+1, rule.Role, maxOriginsPerRole, len(rule.Origins))
		}
		origins := make([]Origin, 0, len(rule.Origins))
		for _, raw := range rule.Origins {
			o, err := ParseOrigin(raw)
			if err != nil {
				return Policy{}, fmt.Errorf("reach rule %d (role %q): %w", i+1, rule.Role, err)
			}
			for _, have := range origins {
				if have == o {
					return Policy{}, fmt.Errorf("reach rule %d (role %q): origin %s is listed twice", i+1, rule.Role, o)
				}
			}
			origins = append(origins, o)
		}
		p.roles = append(p.roles, rule.Role)
		p.reach[rule.Role] = origins
	}
	return p, nil
}

// validIssuer: an absolute https URL (http only for loopback) with no query,
// fragment or user info. It is compared byte for byte with the discovery
// document's issuer and the ID token's iss, so it is never rewritten here.
func validIssuer(issuer string) error {
	if len(issuer) > maxIssuerBytes || strings.TrimSpace(issuer) != issuer || strings.ContainsFunc(issuer, isControlOrSpace) {
		return fmt.Errorf("issuer must be a URL of at most %d characters with no spaces", maxIssuerBytes)
	}
	if u, err := url.Parse(issuer); err != nil || u.User != nil {
		return fmt.Errorf("issuer %q must be an absolute URL with no user info", issuer)
	}
	origin, err := OriginOf(issuer)
	if err != nil {
		return fmt.Errorf("issuer %q: %w", issuer, err)
	}
	rest := issuer[len(origin.String()):]
	if !strings.HasPrefix(issuer, origin.String()) || rest != "" && rest[0] != '/' {
		return fmt.Errorf("issuer %q must be written in lower case with no default port, as the provider's discovery document states it", issuer)
	}
	if strings.ContainsAny(rest, "?#") {
		return fmt.Errorf("issuer %q must not have a query or fragment", issuer)
	}
	if strings.Contains(rest, "{") {
		return fmt.Errorf("issuer %q is a template; use your tenant's issuer, e.g. https://login.microsoftonline.com/<tenant-id>/v2.0", issuer)
	}
	return nil
}

func validClientID(id string) error {
	if utf8.RuneCountInString(id) > maxClientIDRunes || strings.ContainsFunc(id, isControlOrSpace) {
		return fmt.Errorf("client ID must be 1-%d characters with no spaces", maxClientIDRunes)
	}
	return nil
}

// validRole matches Entra app role values: no spaces, at most 120 characters.
func validRole(role string) error {
	if role == "" || utf8.RuneCountInString(role) > maxRoleRunes || strings.ContainsFunc(role, isControlOrSpace) {
		return fmt.Errorf("role must be 1-%d characters with no spaces (the app role's Value)", maxRoleRunes)
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
