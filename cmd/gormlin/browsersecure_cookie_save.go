package main

import (
	"context"
	"errors"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

type secureCookieSaveObservation struct {
	Generation                    cef.SecureGeneration
	State                         string
	Settled, Saved, NewestUnsaved bool
	Native                        cef.NativeOwnership
	Error                         error
	NativeError                   error
}

type secureCookieSave struct {
	mu          sync.Mutex
	observation secureCookieSaveObservation
	export      *cef.CookieExportTicket
	changed     chan struct{}
}

func (s *secureCookieSave) Observe() (secureCookieSaveObservation, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.observation
	var changed <-chan struct{} = s.changed
	if s.export != nil {
		native, next := s.export.Observe()
		o.Native = native.Native
		o.NativeError = native.NativeError
		if o.Settled && native.Native != cef.NativeRetired {
			changed = next
		}
	}
	return o, changed
}
func (s *secureCookieSave) Wait(ctx context.Context) (secureCookieSaveObservation, error) {
	for {
		o, changed := s.Observe()
		if o.Settled {
			return o, o.Error
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-changed:
		}
	}
}

// Starts/joins the one policy save. A Wait deadline cannot remove its native
// export owner. Once export waiting is abandoned, no late result writes the jar.
func (b *browserWiring) saveSecureCookies(ctx context.Context, why string) *secureCookieSave {
	operation, err := b.admitSecureCookieSave(ctx, why, false, "")
	if err == nil {
		return operation
	}
	b.secure.mu.Lock()
	generation := b.secure.generation
	b.secure.mu.Unlock()
	return skippedSecureCookieSave(generation, err)
}

func skippedSecureCookieSave(generation cef.SecureGeneration, err error) *secureCookieSave {
	return &secureCookieSave{changed: make(chan struct{}), observation: secureCookieSaveObservation{
		Generation: generation, State: "not_started", Settled: true, Native: cef.NativeRetired, Error: err}}
}

// Admission and the final publication fence share secure.mu. Every operation
// admitted before that fence is joined; no post-fence retry can escape it.
func (b *browserWiring) admitSecureCookieSave(ctx context.Context, why string, final bool, expected string) (*secureCookieSave, error) {
	s := &b.secure
	s.mu.Lock()
	if expected != "" && (s.generation.String() != expected || (!final && (s.profile == nil || s.mode != secureModeSealed || s.cookies != secureModeSealed))) {
		s.mu.Unlock()
		return nil, errors.New("secure cookie retry generation unavailable")
	}
	if (s.saveFinalizing && !final) || (final && !s.saveFinalizing) {
		s.mu.Unlock()
		return nil, errors.New("secure cookie publication is fenced for final retirement")
	}
	if existing := s.save; existing != nil {
		o, _ := existing.Observe()
		if !o.Settled {
			s.mu.Unlock()
			return existing, nil
		}
	}
	operation := &secureCookieSave{changed: make(chan struct{}), observation: secureCookieSaveObservation{
		Generation: s.generation, State: "not_applicable", Settled: true, Native: cef.NativeRetired}}
	jar, profile, generation := s.jar, s.profile, s.generation
	if jar == nil || profile == nil || s.mode != secureModeSealed || s.cookies != secureModeSealed {
		s.mu.Unlock()
		return operation, nil
	}
	operation.observation.State, operation.observation.Settled, operation.observation.Native = "saving", false, cef.NativePending
	operation.export = b.adapter.host.ExportSecureCookiesFor(ctx, profile)
	s.save = operation
	s.saveStatus.State, s.saveStatus.Generation = "saving", generation.String()
	s.saveStatus.ErrorCode, s.saveStatus.Message = "", "Saving a secure cookie snapshot."
	s.saveStatus.Retryable = false
	s.mu.Unlock()
	b.postSecurePersistenceState()
	b.startBrowserSettlement(func() {
		o, err := operation.export.Wait(ctx)
		if err != nil {
			operation.export.AbandonPublication()
		}
		complete := err == nil && o.Settled && o.Complete && !o.Capped && o.Generation == generation && o.Seen == o.Total
		if !complete && err == nil {
			err = errors.New("secure cookie snapshot was incomplete")
		}
		s.mu.Lock()
		current := s.generation == generation && s.save == operation && s.cookies == secureModeSealed && s.profile != nil
		s.mu.Unlock()
		if !current && err == nil {
			err = errors.New("secure cookie save generation retired")
		}
		// No lock crosses IO. The session/retirement owner joins this operation
		// before releasing the profile or admitting another generation.
		if err == nil {
			err = jar.Save(o.Cookies, time.Now())
		}
		state := "saved"
		if err != nil {
			state = "failed"
		}
		operation.mu.Lock()
		operation.observation.State, operation.observation.Settled = state, true
		operation.observation.Saved, operation.observation.NewestUnsaved = err == nil, err != nil
		operation.observation.Error = err
		close(operation.changed)
		operation.changed = make(chan struct{})
		operation.mu.Unlock()
		s.mu.Lock()
		if s.generation == generation && s.save == operation {
			s.saveStatus.State = state
			s.saveStatus.NewestUnsaved = err != nil
			s.saveStatus.Retryable = err != nil && s.profile != nil && s.cookies == secureModeSealed && !s.saveFinalizing
			s.saveStatus.ErrorCode, s.saveStatus.Message = "", ""
			if err != nil {
				s.saveStatus.ErrorCode = "secure_cookie_save_failed"
				s.saveStatus.Message = "The latest secure cookies were not saved. The previous sealed jar is unchanged."
			} else {
				now := time.Now().UTC()
				s.saveStatus.SavedAt = &now
			}
			s.signalLocked()
		}
		s.mu.Unlock()
		b.log.Info("browser.secure.cookie_save", "module", "browser", "receipt", true, "generation", generation.String(),
			"why", why, "outcome", state, "count", o.Seen, "total", o.Total, "capped", o.Capped, "complete", complete)
		b.postSecurePersistenceState()
	})
	return operation, nil
}

func (b *browserWiring) retrySecureCookieSave(ctx context.Context, expected string) error {
	if expected == "" {
		return errors.New("secure cookie retry generation unavailable")
	}
	// Retain the operation after the short control request ends.
	saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	save, err := b.admitSecureCookieSave(saveCtx, "operator_retry", false, expected)
	if err != nil {
		cancel()
		return err
	}
	b.startBrowserSettlement(func() { _, _ = save.Wait(context.Background()); cancel() })
	return nil
}
