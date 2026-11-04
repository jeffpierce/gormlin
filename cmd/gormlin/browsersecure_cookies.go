package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const secureCookieSaveInterval = 30 * time.Second

// secureJarStore is the sealed cookie jar as the browser uses it: Load drops
// expired cookies, Save keeps only persistent ones, encrypted at rest.
type secureJarStore interface {
	Load(now time.Time) ([]cef.SecureCookie, error)
	Save(cookies []cef.SecureCookie, now time.Time) error
}

// loadSealedCookies puts the saved persistent cookies into a sealed session's
// fresh profile before its first secure tab navigates. The jar is opened once
// per process, at the first sealed session; without it, secure tabs keep
// cookies in memory only, and the shell says so on the reach line. Caller
// holds b.secure.sessionMu.
func (b *browserWiring) loadSealedCookies(ctx context.Context) {
	s := &b.secure
	if !s.jarOpened {
		s.jarOpened = true
		// Fails, never falling back to plaintext, when the OS secret store is unavailable.
		jar, err := openSealedJar(s.dataRoot)
		if err != nil {
			s.jarCause = "sealed_jar_unavailable"
			b.log.Warn("browser.secure.cookies_memory_only", "module", string(seam.ModuleBrowser), "receipt", true,
				"cause", s.jarCause, "error", err, "effect", "secure_tabs_work_cookies_end_with_the_session")
		} else {
			s.mu.Lock()
			s.jar = jar
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	jar := s.jar
	s.mu.Unlock()
	if jar == nil || b.adapter == nil {
		b.setSecureCookies("memory_only", s.jarCause)
		return
	}
	started := time.Now()
	saved, err := jar.Load(time.Now())
	if err != nil {
		// An unreadable jar is kept as it is: saving over it would destroy it.
		s.mu.Lock()
		s.jar = nil
		s.mu.Unlock()
		s.jarCause = "sealed_jar_unreadable"
		b.log.Warn("browser.secure.cookies_memory_only", "module", string(seam.ModuleBrowser), "receipt", true,
			"cause", s.jarCause, "error", err, "effect", "secure_tabs_work_cookies_end_with_the_session")
		b.setSecureCookies("memory_only", s.jarCause)
		return
	}
	importCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	set, failed, err := b.adapter.host.ImportSecureCookies(importCtx, saved)
	cancel()
	b.setSecureCookies("sealed", "")
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "saved", len(saved),
		"set", set, "failed", failed, "wait_ms", time.Since(started).Milliseconds()}
	if err != nil || failed > 0 {
		b.log.Warn("browser.secure.cookies_loaded", append(args, "effect", "some_saved_secure_cookies_not_restored", "error", err)...)
	} else {
		b.log.Info("browser.secure.cookies_loaded", args...)
	}
}

func (b *browserWiring) setSecureCookies(state, cause string) {
	b.secure.mu.Lock()
	b.secure.cookies, b.secure.cookiesCause = state, cause
	b.secure.mu.Unlock()
	b.postState()
}

// saveSecureCookies seals the profile's persistent cookies. It saves only
// inside a live sealed session: after a session ends the profile is a new,
// empty one, and saving it would erase the jar. Session cookies stay in memory
// and end with the session. Caller holds b.secure.sessionMu.
func (b *browserWiring) saveSecureCookies(ctx context.Context, why string) {
	b.secure.mu.Lock()
	jar, mode := b.secure.jar, b.secure.mode
	b.secure.mu.Unlock()
	if jar == nil || mode != secureModeSealed || b.adapter == nil {
		return
	}
	started := time.Now()
	cookies, capped, err := b.adapter.host.ExportSecureCookies(ctx)
	if err == nil {
		persistent := cookies[:0:0]
		for _, c := range cookies {
			if !c.Expires.IsZero() {
				persistent = append(persistent, c)
			}
		}
		if err = jar.Save(persistent, time.Now()); err == nil {
			args := []any{"module", string(seam.ModuleBrowser), "why", why, "persistent", len(persistent),
				"session_kept_in_memory", len(cookies) - len(persistent), "capped", capped,
				"wait_ms", time.Since(started).Milliseconds()}
			if why == "periodic" {
				b.log.Debug("browser.secure.cookies_saved", args...)
			} else {
				b.log.Info("browser.secure.cookies_saved", append(args, "receipt", true)...)
			}
			return
		}
	}
	b.log.Warn("browser.secure.cookies_save_failed", "effect", "secure_cookies_since_last_save_lost_on_exit", "module", string(seam.ModuleBrowser), "receipt", true,
		"why", why, "error", err, "wait_ms", time.Since(started).Milliseconds())
}

// ensureSecureSaveLoop saves every secureCookieSaveInterval while this sealed
// session lives; the session's end saves once more itself (endSecureSession),
// so the loop stops without saving when its session is gone.
func (b *browserWiring) ensureSecureSaveLoop() {
	s := &b.secure
	s.mu.Lock()
	if s.savingGeneration == s.generation || s.jar == nil || s.mode != secureModeSealed {
		s.mu.Unlock()
		return
	}
	s.savingGeneration = s.generation // an older session's loop stops at its next tick
	generation := s.generation
	s.mu.Unlock()
	go func() {
		ticker := time.NewTicker(secureCookieSaveInterval)
		defer ticker.Stop()
		for range ticker.C {
			b.mu.Lock()
			stopping := b.shuttingDown
			b.mu.Unlock()
			s.sessionMu.Lock()
			s.mu.Lock()
			live := !stopping && s.generation == generation && s.mode == secureModeSealed
			s.mu.Unlock()
			if live {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				b.saveSecureCookies(ctx, "periodic")
				cancel()
			}
			s.sessionMu.Unlock()
			if !live {
				return
			}
		}
	}()
}
