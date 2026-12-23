package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A summary overflow is not an HTTP retry. Keep the adapter and its parent
// open until the chunk owner has fitted and retained the smaller request.
type summaryCutKey struct{}
type summaryCut struct {
	adapters provider.AttemptRecord
	owner    *providerAttemptEnd
}

func (s *summaryCut) context(ctx context.Context) context.Context {
	return context.WithValue(provider.WithSummaryAttempt(ctx, &s.adapters), summaryCutKey{}, s)
}

func (s *summaryCut) settle(cut bool) {
	decision := "summary_not_cut"
	if cut {
		decision = "summary_cut"
	}
	s.adapters.Settle(cut, decision)
	if e := s.owner; e != nil {
		s.owner = nil
		// Resolve the cause after the adapter ends so a final failure links
		// to its event exactly as it does outside compaction.
		e.terminal(e.dispatchErr)
		if cut {
			e.unit.SetOutcome(seam.UnitOutcomeSuperseded)
			e.unit.Set("summary_cut", true)
		}
		e.unit.End(&e.err)
	}
}

func (e *providerAttemptEnd) finishUnit() {
	if p := recover(); p != nil {
		defer e.unit.End(&e.err)
		panic(p)
	}
	if s, _ := e.ctx.Value(summaryCutKey{}).(*summaryCut); s != nil && s.owner == e {
		return
	}
	e.unit.End(&e.err)
}
