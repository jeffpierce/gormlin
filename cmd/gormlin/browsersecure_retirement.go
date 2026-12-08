package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (b *browserWiring) secureRetirementPending() bool {
	s := &b.secure
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retiring || s.mode != "" || s.starting
}

func (b *browserWiring) endSecureSession(why string) {
	if b.sessionSaveFenced() || b.adapter == nil {
		return
	}
	s := &b.secure
	// The tab projection and creation eligibility are sampled under the same
	// short b.mu -> secure.mu claim; no stale empty observation crosses it.
	b.mu.Lock()
	s.mu.Lock()
	hasTab := false
	for _, tab := range b.tabs {
		hasTab = hasTab || tab.Secure
	}
	if hasTab || s.mode == "" || s.starting || s.creating > 0 || s.retiring {
		s.mu.Unlock()
		b.mu.Unlock()
		return
	}
	s.retiring = true
	generation := s.generation
	s.signalLocked()
	s.mu.Unlock()
	b.mu.Unlock()
	b.retireSecureGeneration(generation, why, false)
}

// Retains the profile and final policy save until all native callbacks release.
// During host shutdown the caller can observe safe transfer before destruction.
func (b *browserWiring) retireSecureGeneration(generation cef.SecureGeneration, why string, hostClose bool) {
	s := &b.secure
	s.mu.Lock()
	if s.generation != generation || s.retirementWorker {
		// A sign-out reaching a close already under way upgrades it: the same ticket (or the one that replaces a
		// declined one) runs forced natively, and the running worker follows it to the end.
		upgrade := s.generation == generation && s.retirementWorker && s.discardGeneration == generation && !hostClose
		s.mu.Unlock()
		if upgrade {
			b.adapter.host.RetireSecureForced(generation)
		}
		return
	}
	s.retirementWorker = true
	s.retiring = true
	s.retirementPolicyDone = false
	// A signed-out generation closes forced: no page's leave prompt or veto keeps it open.
	forced := s.discardGeneration == generation
	s.signalLocked()
	s.mu.Unlock()
	var ticket *cef.ProfileRetireTicket
	if forced {
		ticket = b.adapter.host.RetireSecureForced(generation)
	} else {
		ticket = b.adapter.host.RetireSecure(generation)
	}
	s.mu.Lock()
	if s.generation != generation {
		s.mu.Unlock()
		return
	}
	s.retiring, s.retirement, s.retirementPolicyDone = true, ticket, false
	s.signalLocked()
	s.mu.Unlock()
	reportedBlocker := false
	for {
		o, changed := ticket.Observe()
		if o.Error != nil && !reportedBlocker {
			reportedBlocker = true
			b.log.Warn("browser.secure.retirement_blocked", "module", "browser", "receipt", true,
				"generation", generation.String(), "native_ownership", o.Native, "effect", "secure_profile_retained")
			b.mu.Lock()
			if len(b.tabOrder) == 0 {
				b.stateError = "Secure session retirement is blocked. Its native owners remain held; New secure tab retries the retained retirement."
			}
			b.mu.Unlock()
			b.postSecurePersistenceState()
		}
		if o.Declined {
			s.mu.Lock()
			if s.generation == generation {
				s.retiring = false
				s.retirementWorker = false
				s.signalLocked()
			}
			s.mu.Unlock()
			b.mu.Lock()
			if len(b.tabOrder) == 0 {
				b.stateError = "The secure session is still active because a page declined close. Its data has not been discarded."
			}
			b.mu.Unlock()
			b.postSecurePersistenceState()
			b.resumeSecureContinuations()
			return
		}
		if o.Native == cef.NativeTransferred || o.Retired {
			break
		}
		<-changed
	}
	// A preliminary save may still own an older snapshot. Join it before the
	// final post-content-close attempt; no mutex is held while waiting.
	s.mu.Lock()
	// All native content/windows have transferred. Anything admitted before
	// this fence is the retained previous owner; nothing may replace it later.
	s.saveFinalizing = true
	s.saveStatus.Retryable = false
	previous := s.save
	discard := s.discardGeneration == generation
	s.signalLocked()
	s.mu.Unlock()
	b.postSecurePersistenceState()
	if previous != nil {
		_, _ = previous.Wait(context.Background())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	var save *secureCookieSave
	var saveErr error
	if discard { // a signed-out session's cookies are discarded, never saved
		save = discardedSecureCookieSave(generation)
	} else {
		save, saveErr = b.admitSecureCookieSave(ctx, why, true, generation.String())
	}
	if saveErr != nil {
		save = skippedSecureCookieSave(generation, saveErr)
	}
	s.mu.Lock()
	if s.generation == generation {
		s.retirementSave = save
		s.signalLocked()
	}
	s.mu.Unlock()
	_, _ = save.Wait(context.Background())
	cancel()
	s.mu.Lock()
	profile := s.profile
	if s.generation == generation {
		s.profile = nil
		s.saveStatus.Retryable = false
		s.signalLocked()
	} else {
		profile = nil
	}
	s.mu.Unlock()
	if profile != nil {
		profile.Release()
	}
	s.mu.Lock()
	if s.generation == generation {
		s.retirementPolicyDone = true
		s.signalLocked()
	}
	s.mu.Unlock()
	for {
		o, changed := ticket.Observe()
		if o.Retired && o.Native == cef.NativeRetired {
			break
		}
		<-changed
	}
	s.mu.Lock()
	if s.generation == generation {
		s.mode, s.cookies, s.cookiesCause = "", "", ""
		s.retiring = false
		s.retirementWorker = false
		s.signalLocked()
	}
	s.mu.Unlock()
	b.retirePagePermissionSession(generation)
	b.log.Info("browser.secure.session_retired", "module", "browser", "receipt", true, "generation", generation.String(), "why", why, "native_retired", true)
	b.postSecurePersistenceState()
	if !hostClose && !b.sessionSaveFenced() {
		b.restoreFinalTabIfNone(0, "secure_session_retired")
	}
}
