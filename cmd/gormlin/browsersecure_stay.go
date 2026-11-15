package main

// Stay preserves the exact native generation. This single watcher pauses over
// reversible retirement/host fences and resumes after matching decline/reopen.
func (b *browserWiring) watchSecureIdleAfterStay() {
	s := &b.secure
	s.mu.Lock()
	if s.mode == "" || s.profile == nil || !s.generation.Valid() || (s.idleWatchGeneration == s.generation && s.idleWatchDone != nil) {
		s.mu.Unlock()
		return
	}
	generation := s.generation
	done := make(chan struct{})
	s.idleWatchGeneration, s.idleWatchDone = generation, done
	s.mu.Unlock()
	retired := b.browserRetirementSignal()
	b.startBrowserSettlement(func() {
		defer func() {
			s.mu.Lock()
			close(done)
			if s.idleWatchDone == done {
				s.idleWatchDone = nil
				s.signalLocked()
			}
			s.mu.Unlock()
		}()
		reported := false
		for {
			fenced := b.sessionSaveFenced() || b.browserWindowTearingDown()
			s.mu.Lock()
			live := s.generation == generation && s.mode != "" && s.profile != nil
			paused := s.retiring || fenced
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
			idle, nativeChanged, err := b.adapter.host.SecureGenerationIdle(generation)
			if err != nil {
				if !reported {
					b.log.Warn("browser.secure.idle_census_unavailable", "module", "browser", "generation", generation.String(), "effect", "profile_and_rules_retained")
					reported = true
				}
			} else if idle {
				b.endSecureSession("post_stay_generation_idle")
				// A declined retirement resumes this same owner. Never return
				// through a lost bool handoff or spin while a creation is live.
			} else {
				reported = false
				b.mu.Lock()
				if len(b.tabOrder) == 0 {
					b.reason = "secure_session_survives_stay"
					b.stateError = "A native secure page or popup kept this session open after Stay. Close it or open a secure tab to continue."
				}
				b.mu.Unlock()
				b.postSecurePersistenceState()
			}
			select {
			case <-retired:
				return
			case <-nativeChanged:
			case <-changed:
			}
		}
	})
}
