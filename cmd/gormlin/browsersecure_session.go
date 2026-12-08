package main

import (
	"context"
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/sso"
)

const (
	secureModeSealed             = "sealed"
	secureModeIncognito          = "incognito"
	secureIncognitoLabel         = "Incognito: nothing from secure tabs is kept; cookies and site data end when the last secure tab closes (SSO not configured)"
	causeSecureProfileNotRenewed = "secure_profile_not_retired"
)

func (s *secureState) signalLocked() {
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
}

// beginSecureSession claims one creation while retaining the actual native
// generation. Other opens join initialization without holding a native lock.
func (b *browserWiring) beginSecureSession(ctx context.Context) (*cef.ProfileLease, error) {
	s := &b.secure
	for {
		if b.sessionSaveFenced() {
			return nil, fmt.Errorf("secure tab refused during host close")
		}
		s.mu.Lock()
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		if s.signingOut > 0 {
			s.mu.Unlock()
			return nil, fmt.Errorf("%s: sign-out is still clearing the secure session", causeSecureSignOutPending)
		}
		if s.signOutUnfinished {
			s.mu.Unlock()
			return nil, fmt.Errorf("%s: sign-out did not confirm the secure pages closed; restart Gormlin to finish it", causeSecureSignOutUnfinished)
		}
		if s.retiring {
			ticket := s.retirement
			s.mu.Unlock()
			if ticket != nil {
				ticket.Advance()
			}
			return nil, fmt.Errorf("%s: the previous secure session is still retiring", causeSecureProfileNotRenewed)
		}
		if s.starting {
			changed := s.changed
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-changed:
			}
			continue
		}
		if s.mode != "" && s.profile != nil {
			if s.creating == 0 {
				idle, _, err := b.adapter.host.SecureGenerationIdle(s.generation) // retained memory-only census, no native wait
				if err != nil {
					s.mu.Unlock()
					return nil, fmt.Errorf("secure session census unavailable; existing profile retained")
				}
				if idle {
					s.mu.Unlock()
					b.watchSecureIdleAfterStay()
					return nil, fmt.Errorf("the empty secure session must retire before another tab can open")
				}
			}
			s.creating++
			profile := s.profile
			s.mu.Unlock()
			return profile, nil
		}
		s.starting = true
		s.signalLocked()
		s.mu.Unlock()
		break
	}
	acquisition := b.adapter.host.PrepareSecureProfile(ctx)
	_, err := acquisition.Wait(ctx)
	if err != nil {
		acquisition.Release()
		s.mu.Lock()
		s.starting = false
		s.signalLocked()
		s.mu.Unlock()
		return nil, err
	}
	profile, err := acquisition.TakeLease()
	if err != nil {
		acquisition.Release()
		s.mu.Lock()
		s.starting = false
		s.signalLocked()
		s.mu.Unlock()
		return nil, err
	}
	_, reachCause, _ := b.secureReachLine()
	mode := secureModeSealed
	if reachCause == sso.CauseNotConfigured {
		mode = secureModeIncognito
	}
	s.mu.Lock()
	s.mode, s.generation, s.profile = mode, profile.Generation(), profile
	s.cookies, s.cookiesCause = "pending", ""
	s.retirement, s.retirementSave, s.save, s.importTicket = nil, nil, nil, nil
	s.retirementPolicyDone, s.retirementWorker = false, false
	s.idleWatchGeneration, s.idleWatchDone = cef.SecureGeneration{}, nil
	s.saveFinalizing = false
	s.savingLoopDone = nil
	s.saveStatus = seam.BrowserSecureSaveStatus{Generation: s.generation.String(), State: "not_applicable"}
	s.mu.Unlock()
	if mode == secureModeSealed {
		b.loadSealedCookies(ctx, profile)
	} else {
		b.setSecureCookiesFor(profile.Generation(), secureModeIncognito, "")
	}
	s.mu.Lock()
	s.starting = false
	s.creating++
	s.signalLocked()
	s.mu.Unlock()
	b.ensureSecureSaveLoop() // eligible sealed sessions own their saver even if later presentation fails/Stay wins
	b.log.Info("browser.secure.session_started", "module", "browser", "receipt", true, "mode", mode, "generation", profile.Generation().String())
	return profile, nil
}

func (b *browserWiring) finishSecureCreation() {
	s := &b.secure
	s.mu.Lock()
	if s.creating > 0 {
		s.creating--
	}
	s.signalLocked()
	s.mu.Unlock()
	b.secureTabRemoved("secure_creation_settled")
}
func (b *browserWiring) secureIncognito() bool {
	b.secure.mu.Lock()
	defer b.secure.mu.Unlock()
	return b.secure.mode == secureModeIncognito
}
func (b *browserWiring) secureTabRemoved(why string) {
	b.startBrowserSettlement(func() { b.endSecureSession(why) })
}
