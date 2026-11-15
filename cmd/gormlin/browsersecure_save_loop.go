package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (b *browserWiring) resumeSecureContinuations() {
	b.secure.mu.Lock()
	b.secure.signalLocked()
	b.secure.mu.Unlock()
	b.ensureSecureSaveLoop()
	b.watchSecureIdleAfterStay()
}

// One owner survives reversible close/Stay for the same generation. Only
// actual profile/session loss or generation replacement ends its lifetime.
func (b *browserWiring) ensureSecureSaveLoop() {
	s := &b.secure
	s.mu.Lock()
	if !s.generation.Valid() || s.jar == nil || s.profile == nil || s.mode != secureModeSealed || s.cookies != secureModeSealed || s.saveFinalizing {
		s.mu.Unlock()
		return
	}
	generation := s.generation
	if s.savingGeneration == generation && s.savingLoopDone != nil {
		s.mu.Unlock()
		return
	}
	done := make(chan struct{})
	s.savingGeneration, s.savingLoopDone = generation, done
	s.mu.Unlock()
	retired := b.browserRetirementSignal()
	b.startBrowserSettlement(func() {
		defer func() {
			s.mu.Lock()
			close(done)
			if s.savingLoopDone == done && s.savingGeneration == generation {
				s.savingGeneration = cef.SecureGeneration{}
				s.signalLocked()
			}
			s.mu.Unlock()
		}()
		ticker := time.NewTicker(secureCookieSaveInterval)
		defer ticker.Stop()
		for {
			fenced := b.sessionSaveFenced() || b.browserWindowTearingDown()
			s.mu.Lock()
			live := s.generation == generation && s.mode == secureModeSealed && s.cookies == secureModeSealed && s.profile != nil
			paused := s.retiring || s.saveFinalizing || fenced
			changed := s.changed
			s.mu.Unlock()
			if !live {
				return
			}
			if paused {
				select {
				case <-changed:
				case <-retired:
					return
				}
				continue
			}
			select {
			case <-retired:
				return
			case <-changed:
				continue
			case <-ticker.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			save := b.saveSecureCookies(ctx, "periodic")
			_, _ = save.Wait(context.Background())
			cancel()
		}
	})
}
