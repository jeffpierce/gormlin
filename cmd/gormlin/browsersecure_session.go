package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/sso"
)

// A secure session is the span from the first secure tab opening to the last
// one closing. Its mode is latched at the start from the SSO state, so every
// secure tab of one session shares one profile and one retention rule
// (Jeff 2026-11-04, jeff:185):
//   - sealed (SSO configured): history is kept, and persistent cookies are
//     restored from and saved to the sealed jar;
//   - incognito (SSO not configured): nothing is kept, no history and no jar.
//
// Every guard (agents, capture, downloads) applies in both modes. When the
// last secure tab closes, a sealed session saves its cookies, and then the
// in-memory profile is replaced (cef.Host.RenewSecureProfile), so the next
// session starts from an empty profile: cookies, storage, caches and service
// workers of the last one are gone (witnessed 2026-11-04 09:27: a single
// profile kept all of them across secure tabs).
const (
	secureModeSealed    = "sealed"
	secureModeIncognito = "incognito"

	secureIncognitoLabel = "Incognito: nothing from secure tabs is kept; cookies and site data end when the last secure tab closes (SSO not configured)"
)

// beginSecureSessionLocked starts a session when none is live: it latches the
// mode and, for a sealed session, loads the sealed cookies into the fresh
// profile before the first secure tab navigates. Caller holds
// b.secure.sessionMu.
func (b *browserWiring) beginSecureSessionLocked(ctx context.Context) {
	s := &b.secure
	s.mu.Lock()
	live := s.mode != ""
	s.mu.Unlock()
	if live {
		return
	}
	_, reachCause, _ := b.secureReachLine()
	mode := secureModeSealed
	if reachCause == sso.CauseNotConfigured {
		mode = secureModeIncognito
	}
	s.mu.Lock()
	s.mode = mode
	s.generation++
	generation := s.generation
	s.mu.Unlock()
	b.log.Info("browser.secure.session_started", "module", string(seam.ModuleBrowser), "receipt", true,
		"mode", mode, "reach_cause", reachCause, "generation", generation)
	if mode == secureModeSealed {
		b.loadSealedCookies(ctx)
		return
	}
	b.setSecureCookies(secureModeIncognito, "")
}

// secureIncognito reports whether the live secure session keeps nothing. Any
// open secure tab belongs to the live session, so this is its tab's rule too.
func (b *browserWiring) secureIncognito() bool {
	b.secure.mu.Lock()
	defer b.secure.mu.Unlock()
	return b.secure.mode == secureModeIncognito
}

// secureTabRemoved is called after any secure tab leaves b.tabs; the session
// ends off the caller's locks once no secure tab is left.
func (b *browserWiring) secureTabRemoved(why string) {
	go b.endSecureSession(why)
}

func (b *browserWiring) endSecureSession(why string) {
	s := &b.secure
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if b.anySecureTab() {
		return // another secure tab is open: the session goes on
	}
	b.mu.Lock()
	stopping := b.shuttingDown
	b.mu.Unlock()
	s.mu.Lock()
	mode, generation := s.mode, s.generation
	s.mu.Unlock()
	if mode == "" || stopping || b.adapter == nil {
		return // no live session; shutdown saves a sealed session itself
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if mode == secureModeSealed {
		b.saveSecureCookies(ctx, why)
	}
	err := b.adapter.host.RenewSecureProfile(ctx)
	s.mu.Lock()
	s.mode, s.cookies, s.cookiesCause = "", "", ""
	s.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "mode", mode,
		"generation", generation, "why", why, "wait_ms", time.Since(started).Milliseconds()}
	if err != nil {
		b.log.Error("browser.secure.session_ended", append(args, "profile_renewed", false, "error", err,
			"effect", "secure_tabs_cannot_open_until_restart")...)
	} else {
		b.log.Info("browser.secure.session_ended", append(args, "profile_renewed", true)...)
	}
	b.postState()
}
