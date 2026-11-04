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

// openSecureJar opens the sealed jar under the data root
// (browsersecure_jar.go). It fails, never falling back to plaintext, when the
// OS secret store is unavailable.
var openSecureJar func(dataRoot string) (secureJarStore, error)

// loadSecureJar puts the saved persistent cookies into the secure profile
// before the first secure tab navigates. Without a jar, secure tabs keep
// cookies in memory only, and the shell says so on the reach line.
func (b *browserWiring) loadSecureJar(ctx context.Context, host *cef.Host, dataRoot string) {
	b.secure.mu.Lock()
	ready := b.secure.jarReady
	b.secure.mu.Unlock()
	defer close(ready)
	started := time.Now()
	if openSecureJar == nil {
		b.secureCookiesMemoryOnly("sealed_jar_not_in_build", nil)
		return
	}
	jar, err := openSecureJar(dataRoot)
	if err != nil {
		b.secureCookiesMemoryOnly("sealed_jar_unavailable", err)
		return
	}
	saved, err := jar.Load(time.Now())
	if err != nil {
		// An unreadable jar is kept as it is: saving over it would destroy it.
		b.secureCookiesMemoryOnly("sealed_jar_unreadable", err)
		return
	}
	importCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	set, failed, err := host.ImportSecureCookies(importCtx, saved)
	cancel()
	b.secure.mu.Lock()
	b.secure.jar, b.secure.cookies, b.secure.cookiesCause = jar, "sealed", ""
	b.secure.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "saved", len(saved),
		"set", set, "failed", failed, "wait_ms", time.Since(started).Milliseconds()}
	if err != nil || failed > 0 {
		b.log.Warn("browser.secure.cookies_loaded", append(args, "error", err)...)
	} else {
		b.log.Info("browser.secure.cookies_loaded", args...)
	}
	b.postState()
	b.ensureSecureSaveLoop()
}

func (b *browserWiring) secureCookiesMemoryOnly(cause string, err error) {
	b.secure.mu.Lock()
	b.secure.cookies, b.secure.cookiesCause = "memory_only", cause
	b.secure.mu.Unlock()
	b.log.Warn("browser.secure.cookies_memory_only", "module", string(seam.ModuleBrowser), "receipt", true,
		"cause", cause, "error", err, "effect", "secure_tabs_work_cookies_end_at_close")
	b.postState()
}

// saveSecureCookies seals the secure profile's persistent cookies. Session
// cookies stay in memory and end with the process.
func (b *browserWiring) saveSecureCookies(ctx context.Context, why string) {
	b.secure.mu.Lock()
	jar := b.secure.jar
	b.secure.mu.Unlock()
	if jar == nil || b.adapter == nil {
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
	b.log.Warn("browser.secure.cookies_save_failed", "module", string(seam.ModuleBrowser), "receipt", true,
		"why", why, "error", err, "wait_ms", time.Since(started).Milliseconds())
}

// ensureSecureSaveLoop saves every secureCookieSaveInterval while any secure
// tab exists; the tick that finds none saves once more and stops.
func (b *browserWiring) ensureSecureSaveLoop() {
	live := b.anySecureTab() // b.mu before secure.mu
	b.secure.mu.Lock()
	if b.secure.saving || b.secure.jar == nil || !live {
		b.secure.mu.Unlock()
		return
	}
	b.secure.saving = true
	b.secure.mu.Unlock()
	go func() {
		ticker := time.NewTicker(secureCookieSaveInterval)
		defer ticker.Stop()
		for range ticker.C {
			b.mu.Lock()
			stopping := b.shuttingDown
			b.mu.Unlock()
			if stopping {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			b.saveSecureCookies(ctx, "periodic")
			cancel()
			if !b.anySecureTab() {
				break
			}
		}
		b.secure.mu.Lock()
		b.secure.saving = false
		b.secure.mu.Unlock()
	}()
}

func (b *browserWiring) anySecureTab() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tab := range b.tabs {
		if tab.Secure {
			return true
		}
	}
	return false
}
