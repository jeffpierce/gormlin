package palace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A gate exists only while a database has an active rebuild. Waiters retain
// its channel, not a map entry, and may abandon the wait on cancellation.
type indexCoverageGate struct {
	done      chan struct{}
	discarded bool
}

func (p *IndexCoverage) enterCoverage(ctx context.Context, database string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.gates == nil {
			p.gates = make(map[string]*indexCoverageGate)
		}
		if gate := p.gates[database]; gate != nil {
			wait := gate.done
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-wait:
			}
			continue
		}
		gate := &indexCoverageGate{done: make(chan struct{})}
		p.gates[database] = gate
		p.mu.Unlock()
		return func() {
			p.mu.Lock()
			delete(p.gates, database)
			close(gate.done)
			p.mu.Unlock()
		}, nil
	}
}

// buildCoverage is called under the database gate. Both the old ready state
// and this in-flight state count toward the same retention budget.
func (p *IndexCoverage) buildCoverage(ctx context.Context, view View, pin BuiltUnder) (*indexCoverageState, error) {
	started := time.Now()
	database, gen := view.Database(), view.Generation()
	if database == "" || gen.Database != database {
		return nil, projectionUnavailable("The Palace coverage view identity is invalid.", CauseProjectionUnavailable)
	}
	p.mu.Lock()
	old := p.states[database]
	previous := ProjectionEmpty
	if old != nil {
		previous = old.state
	}
	entries, bytes := indexCoverageFootprint(old)
	p.mu.Unlock()
	// Account for the gate/channel, database map/key, reply struct and both
	// bounded sample copies. Per-cohort reply allocation is reserved by the
	// builder as each cohort is admitted.
	admissionBytes := int64(4096 + len(database))
	remainingEntries, remainingBytes := ProjectionMaxEntries-entries, int64(ProjectionMaxRetainedBytes)-bytes-admissionBytes
	counts, missing, legacy, err := computeIndexCoverageWithinBudget(ctx, view, pin.Cohort, remainingEntries, remainingBytes)
	if err != nil {
		if ctx.Err() != nil {
			p.logCoverageCancellation(database, gen, pin, ctx.Err())
			return nil, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.logCoverageCancellation(database, gen, pin, err)
			return nil, err
		}
		p.diagnosticRebuild(database, gen, pin.Cohort, pin.ConfigRevision, previous, previous, indexCoverageCounts{}, started, "error", err.Error(), old)
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		p.logCoverageCancellation(database, gen, pin, err)
		return nil, err
	}
	gen.Database, gen.Digest = strings.Clone(gen.Database), strings.Clone(gen.Digest)
	pin.Cohort.Model, pin.Cohort.InputScheme = strings.Clone(pin.Cohort.Model), strings.Clone(pin.Cohort.InputScheme)
	pin.Cohort.ModelDigest = strings.Clone(pin.Cohort.ModelDigest)
	st := &indexCoverageState{generation: gen, builtUnder: pin, state: ProjectionReady, counts: counts,
		missingSample: missing, legacySample: legacy, builtAt: time.Now().UTC(), rebuildMillis: time.Since(started).Milliseconds()}
	newEntries, newBytes := indexCoverageFootprint(st)
	if newEntries > remainingEntries || newBytes > remainingBytes {
		err := projectionUnavailable("The Palace index coverage exceeds its retention bound.", CauseProjectionBoundExceeded)
		p.diagnosticRebuild(database, gen, pin.Cohort, pin.ConfigRevision, previous, previous, indexCoverageCounts{}, started, "error", err.Error(), old)
		return nil, err
	}
	return st, nil
}

func (p *IndexCoverage) logCoverageCancellation(database string, gen Generation, pin BuiltUnder, err error) {
	if p.log != nil {
		p.log.Debug("palace coverage rebuild cancelled", "module", string(seam.ModulePalaceIndexCoverage),
			"database", database, "generation", gen.Sequence, "config_revision", pin.ConfigRevision,
			"cause", err.Error(), "effect", "previous coverage retained")
	}
}

func (p *IndexCoverage) markCoverageUnavailable(ctx context.Context, database string, pin BuiltUnder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	gate := p.gates[database]
	if ctx.Err() != nil || gate == nil || gate.discarded ||
		(p.pinSet && (p.cohort != pin.Cohort || p.configRevision != pin.ConfigRevision)) {
		return
	}
	p.states[strings.Clone(database)] = &indexCoverageState{state: ProjectionUnavailable}
}

// publishCoverage leaves a moved build out of the shared cache. Its caller can
// still return the coherent reply built from its held View and request pin.
func (p *IndexCoverage) publishCoverage(ctx context.Context, database string, st *indexCoverageState) (bool, string, error) {
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return false, "", err
	}
	gate := p.gates[database]
	old := p.states[database]
	cause := ""
	switch {
	case gate == nil:
		cause = "rebuild_gate_missing"
	case gate.discarded:
		cause = "rebuild_gate_discarded"
	case p.pinSet && (p.cohort != st.builtUnder.Cohort || p.configRevision != st.builtUnder.ConfigRevision):
		cause = "coverage_pin_changed"
	case old != nil && old.generation.Sequence > st.generation.Sequence:
		cause = "newer_generation_published"
	case old != nil && old.generation.Sequence == st.generation.Sequence && old.generation.Digest != "" && old.generation.Digest != st.generation.Digest:
		cause = "generation_digest_changed"
	}
	if cause != "" {
		p.mu.Unlock()
		return false, cause, nil
	}
	previous := ProjectionEmpty
	if old != nil {
		previous = old.state
	}
	p.states[strings.Clone(database)] = st
	p.mu.Unlock()
	p.diagnosticRebuild(database, st.generation, st.builtUnder.Cohort, st.builtUnder.ConfigRevision,
		previous, ProjectionReady, st.counts, st.builtAt.Add(-time.Duration(st.rebuildMillis)*time.Millisecond), "ok", "", st)
	return true, "", nil
}
