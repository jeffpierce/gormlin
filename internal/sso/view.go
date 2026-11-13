package sso

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CauseSessionExpired is the session's cause once its ID token has expired.
const CauseSessionExpired = "session_expired"

// Raw reads the section without validating it, so Admin can show an invalid
// hand edit next to its cause.
func (s *Store) Raw() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw Settings
	_, _ = s.sec.Read(SectionName, &raw)
	if raw.Reach == nil {
		raw.Reach = []ReachRule{}
	}
	for i := range raw.Reach {
		if raw.Reach[i].Origins == nil {
			raw.Reach[i].Origins = []string{}
		}
	}
	return raw
}

// View is the Admin reply: settings, what to register, and the session.
func (a *Authority) View(commandID seam.OpaqueID) Reply {
	reply := Reply{SchemaVersion: SchemaSecureBrowsing, CommandID: commandID, Registration: registration(),
		Session: SessionView{Roles: []string{}, ReachOrigins: []string{}}}
	policy, err := a.Policy()
	if err != nil {
		reply.Settings, reply.ConfigError = a.cfg.Store.Raw(), err.Error()
	} else {
		reply.Settings = policy.Settings()
	}
	if a.cfg.Vault == nil {
		reply.Session.PersistError = "The refresh token cannot be sealed on this machine (" + errorText(a.cfg.VaultError) + "), so the sign-in lasts only while Gormlin runs."
	}
	view := &reply.Session
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.persistErr != "" {
		view.PersistError = "The refresh token could not be sealed on this machine (" + a.persistErr + "), so the sign-in lasts only while Gormlin runs."
	}
	view.Cause = a.cause
	if s := a.session; s != nil && err == nil && s.issuer == policy.issuer && s.clientID == policy.clientID {
		view.Name, view.PreferredUsername = s.claims.Name, s.claims.PreferredUsername
		view.Roles = append(view.Roles, s.claims.Roles...)
		view.ExpiresAt = s.claims.Expiry.UTC().Format(time.RFC3339)
		for _, o := range policy.Origins(s.claims.Roles) {
			view.ReachOrigins = append(view.ReachOrigins, o.String())
		}
		view.State = StateSignedIn
		if !a.now().Before(s.claims.Expiry) {
			view.State, view.Cause = StateSignedOut, CauseSessionExpired
		}
	}
	switch {
	case err != nil:
		view.State = StateConfigInvalid
	case !policy.Configured():
		view.State = StateNotConfigured
	case a.pending != nil:
		view.State = StateSigningIn
		if !a.pending.deadline.IsZero() {
			view.SignInDeadline = a.pending.deadline.UTC().Format(time.RFC3339)
		}
	case view.State == StateSignedIn:
	case a.restoring:
		view.State = StateRestoring
	default:
		view.State = StateSignedOut
	}
	return reply
}
