package main

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/bridge"
)

type browserStageApplyState struct {
	mu       sync.Mutex
	sequence uint64
	pending  *browserStageRequest
	running  bool
}

type browserStageRequest struct {
	event  bridge.StageRectEvent
	ctx    context.Context
	finish func()
	admit  func() error // caller holds b.mu; memory-only original epoch/negotiation validation
}

// The newest desired geometry coalesces, but the running native ticket is
// always joined. A newer feed invalidates an older effect before native entry.
func (b *browserWiring) StageRect(ev bridge.StageRectEvent) {
	if b.gate.EngineMissing {
		return
	}
	ctx, finish, err := b.beginOrdinaryDriver(context.Background())
	admit := func() error { return b.admitOrdinaryMutationLocked(ctx) }
	if err != nil {
		b.mu.Lock()
		adapter := b.adapter
		b.mu.Unlock()
		if adapter == nil {
			return
		}
		ctx, err = adapter.host.ClosePresentationContext(context.Background())
		if err != nil {
			return
		}
		finish = func() {}
		admit = func() error { return adapter.host.ValidateClosePresentationContext(ctx) }
	}
	ev.Occlusions = append([]bridge.StageRectOcclusion(nil), ev.Occlusions...)
	s := &b.persistence.stageApply
	s.mu.Lock()
	b.mu.Lock()
	if admit() != nil {
		b.mu.Unlock()
		s.mu.Unlock()
		finish()
		return
	}
	s.sequence++
	old := s.pending
	s.pending = &browserStageRequest{event: ev, ctx: ctx, finish: finish, admit: admit}
	previous, first := b.stageVisible, ev.Visible && !b.stageShownOnce
	handle, tabID := b.activeHandle, b.activeTabID
	b.stageVisible = ev.Visible
	b.stageShownOnce = b.stageShownOnce || ev.Visible
	b.mu.Unlock()
	if old != nil {
		old.finish()
	}
	if previous != ev.Visible {
		b.logStageTransition(handle, tabID, stageVisibilityCause(ev, previous), previous, ev, first, nil)
	}
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()
	b.startBrowserSettlement(func() {
		for {
			s.mu.Lock()
			if s.pending == nil {
				s.running = false
				s.mu.Unlock()
				return
			}
			current, sequence := *s.pending, s.sequence
			s.pending = nil
			s.mu.Unlock()
			b.applyStageRect(current.ctx, current.event, sequence, current.admit)
			current.finish()
		}
	})
}

func (s *browserStageApplyState) current(sequence uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sequence == sequence
}
