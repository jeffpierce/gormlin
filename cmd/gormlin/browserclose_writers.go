package main

import (
	"context"
	"errors"
	"sync"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/library"
)

type browserWriterJoinObservation struct {
	Ready, Retired      bool
	Ordinary            library.SessionSaveObservation
	OrdinaryReady       bool
	Secure              secureCookieSaveObservation
	SecurePolicySettled bool
	Native              cef.NativeOwnership
	Error               error
}
type browserWriterJoin struct {
	mu          sync.Mutex
	observation browserWriterJoinObservation
	changed     chan struct{}
}

func (j *browserWriterJoin) Observe() (browserWriterJoinObservation, <-chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.observation, j.changed
}
func (j *browserWriterJoin) Wait(ctx context.Context) (browserWriterJoinObservation, error) {
	for {
		o, changed := j.Observe()
		if o.Ready || o.Error != nil {
			return o, o.Error
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-changed:
		}
	}
}

func (b *browserWiring) JoinWriters(attempt *cef.ShutdownAttempt) (*browserWriterJoin, error) {
	if b.adapter == nil || b.adapter.host == nil {
		return nil, errors.New("browser close host unavailable")
	}
	if err := b.adapter.host.ValidateShutdownAttempt(attempt); err != nil {
		return nil, err
	}
	b.persistence.mu.Lock()
	p := b.persistence.preparation
	if p == nil || p.attempt != attempt || p.declined {
		b.persistence.mu.Unlock()
		return nil, errors.New("browser close preparation changed")
	}
	b.persistence.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.observation.Ready {
		return nil, errors.New("browser close preparation pending")
	}
	if p.join != nil {
		if p.observation.SecureGeneration.Valid() {
			b.adapter.host.RetireSecure(p.observation.SecureGeneration).Advance()
		}
		return p.join, nil
	}
	j := &browserWriterJoin{changed: make(chan struct{}), observation: browserWriterJoinObservation{Native: cef.NativePending}}
	p.join = j
	b.startBrowserSettlement(func() { b.runWriterJoin(p, j) })
	return j, nil
}

func (b *browserWiring) runWriterJoin(p *browserClosePreparation, j *browserWriterJoin) {
	p.mu.Lock()
	revision, generation := p.observation.SessionRevision, p.observation.SecureGeneration
	p.mu.Unlock()
	if b.libraryStore != nil {
		b.startBrowserSettlement(func() { _, _ = b.libraryStore.FlushSession(context.Background(), revision) })
	}
	if generation.Valid() {
		b.startBrowserSettlement(func() { b.retireSecureGeneration(generation, "host_close", true) })
	}
	for {
		b.persistence.mu.Lock()
		declined := p.declined
		b.persistence.mu.Unlock()
		if declined {
			j.mu.Lock()
			j.observation.Error = cef.ErrCloseDeclined
			close(j.changed)
			j.changed = make(chan struct{})
			j.mu.Unlock()
			return // obsolete negotiation, not a retirement claim
		}
		p.mu.Lock()
		revision, captureErr, preparationChanged := p.observation.SessionRevision, p.observation.Error, p.changed
		p.mu.Unlock()
		o := browserWriterJoinObservation{Native: cef.NativeRetired, SecurePolicySettled: !generation.Valid()}
		var ordinaryChanged, secureChanged, saveChanged, retirementChanged, loopDone <-chan struct{}
		if b.libraryStore != nil {
			o.Ordinary, ordinaryChanged = b.libraryStore.ObserveSessionSave()
			o.OrdinaryReady = captureErr == nil && o.Ordinary.PersistedRevision >= revision
			o.Error = o.Ordinary.Error
		} else {
			o.Error = errors.New("browser session persistence unavailable")
		}
		if captureErr != nil {
			o.Error = captureErr
			o.OrdinaryReady = false
		}
		if generation.Valid() {
			s := &b.secure
			s.mu.Lock()
			retirement, save := s.retirement, s.retirementSave
			o.SecurePolicySettled = s.generation == generation && s.retirementPolicyDone
			secureChanged = s.changed
			loopDone = s.savingLoopDone
			s.mu.Unlock()
			if loopDone != nil {
				select {
				case <-loopDone:
					loopDone = nil
				default:
					o.SecurePolicySettled = false
				}
			}
			o.Native = cef.NativePending
			if retirement != nil {
				native, changed := retirement.Observe()
				o.Native = native.Native
				retirementChanged = changed
			}
			if save != nil {
				o.Secure, saveChanged = save.Observe()
				if o.Secure.Native == cef.NativePending {
					o.Native = cef.NativePending
				}
			}
		}
		o.Ready = o.OrdinaryReady && o.SecurePolicySettled && o.Native != cef.NativePending
		o.Retired = o.Ready && o.Native == cef.NativeRetired
		j.mu.Lock()
		j.observation = o
		close(j.changed)
		j.changed = make(chan struct{})
		j.mu.Unlock()
		if o.Retired {
			return
		}
		select {
		case <-p.declinedDone:
		case <-ordinaryChanged:
		case <-secureChanged:
		case <-saveChanged:
		case <-retirementChanged:
		case <-loopDone:
		case <-preparationChanged:
		}
	}
}
