package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

const secureCookieSaveInterval = 30 * time.Second
const (
	causeSealedJarUnavailable = "sealed_jar_unavailable"
	causeSealedJarUnreadable  = "sealed_jar_unreadable"
	causeSealedJarNotRestored = "sealed_jar_not_restored"
)

func secureCookiesMemoryOnly(cause string) string {
	why := "the sealed cookie jar is not in use"
	switch cause {
	case causeSealedJarUnavailable:
		why = "the sealed cookie jar could not be opened on this machine"
	case causeSealedJarUnreadable:
		why = "the sealed cookie jar could not be read, so it is left unchanged"
	case causeSealedJarNotRestored:
		why = "the saved cookies were not completely restored, so the sealed jar is left unchanged"
	case causeSealedJarSignOutPending:
		why = "sign-out could not confirm the sealed jar was removed, so it is not read"
	}
	return "Secure tab cookies are kept in memory only and end when the last secure tab closes: " + why + "."
}

type secureJarStore interface {
	Load(now time.Time) ([]cef.SecureCookie, error)
	Save(cookies []cef.SecureCookie, now time.Time) error
	// Clear removes the jar from disk for a sign-out; the store may not be used after it.
	Clear() error
}

// Only the retained initialization owner calls this, without a mutex held.
// A failed/partial/timed-out import never authorizes writes in this generation.
func (b *browserWiring) loadSealedCookies(ctx context.Context, profile *cef.ProfileLease) {
	s := &b.secure
	generation := profile.Generation()
	if !b.retrySignOutJarClear() {
		// A sign-out could not confirm the jar's removal; its receipt said so. Nothing is read from it.
		b.setSecureCookiesFor(generation, "memory_only", causeSealedJarSignOutPending)
		b.log.Info("browser.secure.cookies_memory_only", "module", "browser", "receipt", true, "generation", generation.String(), "cause", causeSealedJarSignOutPending)
		return
	}
	s.mu.Lock()
	opened, root := s.jarOpened, s.dataRoot
	s.jarOpened = true
	s.mu.Unlock()
	if !opened {
		jar, err := openSealedJar(root)
		s.mu.Lock()
		if err != nil {
			s.jarCause = sealedJarOpenCause(err)
		} else {
			s.jar = jar
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	jar, cause := s.jar, s.jarCause
	s.mu.Unlock()
	if jar == nil {
		b.setSecureCookiesFor(generation, "memory_only", cause)
		return
	}
	saved, err := jar.Load(time.Now())
	if err != nil {
		s.mu.Lock()
		s.jar, s.jarCause = nil, causeSealedJarUnreadable
		s.mu.Unlock()
		b.setSecureCookiesFor(generation, "memory_only", causeSealedJarUnreadable)
		b.log.Warn("browser.secure.cookies_memory_only", "module", "browser", "receipt", true, "generation", generation.String(), "cause", causeSealedJarUnreadable)
		return
	}
	importCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ticket := b.adapter.host.ImportSecureCookiesFor(importCtx, profile, saved)
	s.mu.Lock()
	if s.generation == generation {
		s.importTicket = ticket
	}
	s.mu.Unlock()
	o, err := ticket.Wait(importCtx)
	cancel()
	if err != nil {
		ticket.AbandonPublication()
	}
	complete := err == nil && o.Settled && o.Complete && !o.Capped && o.Generation == generation && o.Original == len(saved) && o.Set == len(saved) && o.Failed == 0 && o.Pending == 0
	state, cause := "memory_only", causeSealedJarNotRestored
	if complete {
		state, cause = secureModeSealed, ""
	}
	b.setSecureCookiesFor(generation, state, cause)
	b.log.Info("browser.secure.cookie_restoration", "module", "browser", "receipt", true, "generation", generation.String(),
		"original", len(saved), "set", o.Set, "failed", o.Failed, "pending", o.Pending, "complete", complete, "capped", o.Capped, "cause", cause)
}

func (b *browserWiring) setSecureCookiesFor(generation cef.SecureGeneration, state, cause string) {
	s := &b.secure
	s.mu.Lock()
	if s.generation != generation || s.mode == "" {
		s.mu.Unlock()
		return
	}
	s.cookies, s.cookiesCause = state, cause
	if state != secureModeSealed {
		s.saveStatus.State = "not_applicable"
		s.saveStatus.Retryable = false
	}
	s.signalLocked()
	s.mu.Unlock()
	b.postSecurePersistenceState()
}

func (b *browserWiring) postSecurePersistenceState() {
	b.mu.Lock()
	b.observation.Revision++
	b.mu.Unlock()
	b.postState()
}
