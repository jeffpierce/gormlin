package palace

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentCoverageAttempt owns its View and its database gate through
// publication. A changed generation is retried with a newly acquired View.
func (p *IndexCoverage) currentCoverageAttempt(ctx context.Context, source ProjectionSource, database string, pin BuiltUnder, sampleLimit int, op string, started time.Time) (seam.PalaceIndexCoverageReply, bool, error) {
	release, err := p.enterCoverage(ctx, database)
	if err != nil {
		return seam.PalaceIndexCoverageReply{}, false, err
	}
	defer release()
	view, err := source.AcquireView(ctx, database)
	if err != nil {
		if ctx.Err() != nil {
			return seam.PalaceIndexCoverageReply{}, false, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return seam.PalaceIndexCoverageReply{}, false, err
		}
		p.markCoverageUnavailable(ctx, database, pin)
		return seam.PalaceIndexCoverageReply{}, false, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	defer view.Release()
	st, err := p.buildCoverage(ctx, view, pin)
	if err != nil {
		return seam.PalaceIndexCoverageReply{}, false, err
	}
	current, err := source.CurrentGeneration(ctx, database)
	if err != nil {
		if ctx.Err() != nil {
			return seam.PalaceIndexCoverageReply{}, false, ctx.Err()
		}
		return seam.PalaceIndexCoverageReply{}, false, err
	}
	if current != st.generation {
		if p.log != nil {
			p.log.Debug("palace coverage generation changed; retrying", "module", string(seam.ModulePalaceIndexCoverage),
				"database", database, "built_generation", st.generation.Sequence, "current_generation", current.Sequence,
				"config_revision", pin.ConfigRevision, "cause", CauseProjectionStale,
				"effect", "read_again_with_current_view", "receipt", true)
		}
		reply := p.reply(database, st, sampleLimit)
		reply.State = string(ProjectionStale)
		return reply, true, nil
	}
	reply := p.reply(database, st, sampleLimit)
	if err := ctx.Err(); err != nil {
		return seam.PalaceIndexCoverageReply{}, false, err
	}
	p.diagnosticRead(op, database, string(FreshnessCurrent), sampleLimit, st, reply.CoveragePercent, started)
	published, cause, err := p.publishCoverage(ctx, database, st)
	if err != nil {
		return seam.PalaceIndexCoverageReply{}, false, err
	}
	if !published && p.log != nil {
		p.log.Info("palace coverage read re-read", "module", string(seam.ModulePalaceIndexCoverage),
			"operation", "projection_read", "op", op, "database", coverageLogIdentifier(database),
			"generation", st.generation.Sequence, "config_revision", pin.ConfigRevision,
			"cause", cause, "effect", "read_again_with_current_view", "receipt", true)
	}
	return reply, !published, nil
}

func (p *IndexCoverage) readCurrentCoverage(ctx context.Context, source ProjectionSource, database string, pin BuiltUnder, sampleLimit int, op string, started time.Time) (seam.PalaceIndexCoverageReply, error) {
	publicationRetries := 0
	for {
		reply, retry, err := p.currentCoverageAttempt(ctx, source, database, pin, sampleLimit, op, started)
		if err != nil || !retry {
			return reply, err
		}
		if reply.Database != "" {
			// A completed reply is still coherent with this request's pinned
			// inputs. Re-read once to prefer newer host inputs; persistent cache
			// movement must not turn that read into a refusal.
			if publicationRetries == 1 {
				if p.log != nil {
					p.log.Info("palace current coverage returned last coherent view", "module", string(seam.ModulePalaceIndexCoverage),
						"operation", "projection_read", "database", coverageLogIdentifier(database),
						"generation", reply.Generation.Sequence, "config_revision", pin.ConfigRevision,
						"cause", CauseProjectionStale, "effect", "returned stamped coverage after one reread", "receipt", true)
				}
				return reply, nil
			}
			publicationRetries++
		}
	}
}

// coverageEligibleView narrows the already-held View only for this scoped
// projection. It never mutates the View or retains the caller's predicate.
type coverageEligibleView struct {
	View
	eligible func(int64) bool
	archive  seam.PalaceArchive
}

func (v coverageEligibleView) includes(id int64, archived bool) bool {
	return v.eligible(id) && (v.archive == seam.PalaceArchiveAll ||
		(v.archive == seam.PalaceArchiveArchived && archived) || (v.archive == seam.PalaceArchiveActive && !archived))
}

func (v coverageEligibleView) EachMemory(ctx context.Context, fn func(Memory) bool) error {
	return v.View.EachMemory(ctx, func(m Memory) bool {
		return !v.includes(m.ID, m.IsArchived) || fn(m)
	})
}

func (v coverageEligibleView) EachVector(ctx context.Context, cohort VectorCohort, fn func(int64, []float32, bool) bool) error {
	return v.View.EachVector(ctx, cohort, func(id int64, vector []float32, archived bool) bool {
		return !v.includes(id, archived) || fn(id, vector, archived)
	})
}

// WithScoped makes the canonical scoped state available only for the duration
// of consume. The callback must not retain it or any of its slices or reenter
// coverage for the same database. The context-aware database admission remains
// held through consumption; no coverage mutex is held across the callback.
func (p *IndexCoverage) WithScoped(ctx context.Context, view View, cohort VectorCohort, configRevision uint64,
	archive seam.PalaceArchive, eligible func(int64) bool, consume func(*indexCoverageState) error) (readErr error) {
	if p == nil || view == nil || eligible == nil || consume == nil ||
		(archive != seam.PalaceArchiveActive && archive != seam.PalaceArchiveArchived && archive != seam.PalaceArchiveAll) {
		return projectionRefused("The scoped Palace coverage request is invalid.", "invalid_request")
	}
	started, op := time.Now(), p.coverageReadOperation()
	defer func() {
		if readErr != nil {
			p.diagnosticReadFailure(op, view.Database(), "scoped", 0, configRevision, cohort, started, readErr)
		}
	}()
	release, err := p.enterCoverage(ctx, view.Database())
	if err != nil {
		return err
	}
	defer release()
	st, err := p.buildCoverage(ctx, coverageEligibleView{View: view, eligible: eligible, archive: archive}, BuiltUnder{Cohort: cohort, ConfigRevision: configRevision})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := consume(st); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.log != nil {
		p.log.Debug("palace scoped coverage completed", "module", string(seam.ModulePalaceIndexCoverage), "op", op,
			"database", coverageLogIdentifier(view.Database()), "generation", st.generation.Sequence,
			"config_revision", configRevision, "archive", archive, "eligible", st.counts.Memories,
			"cohort_qualified", cohortComplete(cohort), "missing", st.counts.Missing, "elapsed_ms", st.rebuildMillis)
	}
	return ctx.Err()
}

// ReadScoped produces an ephemeral canonical coverage result for the caller's
// held generation and exact eligible pool. It never replaces the whole-DB cache.
func (p *IndexCoverage) ReadScoped(ctx context.Context, view View, cohort VectorCohort, configRevision uint64,
	archive seam.PalaceArchive, eligible func(int64) bool) (result seam.PalaceScopedIndexCoverageReply, readErr error) {
	started := time.Now()
	op := p.coverageReadOperation()
	database := ""
	if view != nil {
		database = view.Database()
	}
	defer func() {
		if readErr != nil {
			p.diagnosticReadFailure(op, database, "scoped", 0, configRevision, cohort, started, readErr)
		}
	}()
	if p == nil || view == nil || eligible == nil ||
		(archive != seam.PalaceArchiveActive && archive != seam.PalaceArchiveArchived && archive != seam.PalaceArchiveAll) {
		return seam.PalaceScopedIndexCoverageReply{}, projectionRefused("The scoped Palace coverage request is invalid.", "invalid_request")
	}
	release, err := p.enterCoverage(ctx, view.Database())
	if err != nil {
		return seam.PalaceScopedIndexCoverageReply{}, err
	}
	defer release()
	st, err := p.buildCoverage(ctx, coverageEligibleView{View: view, eligible: eligible, archive: archive}, BuiltUnder{Cohort: cohort, ConfigRevision: configRevision})
	if err != nil {
		return seam.PalaceScopedIndexCoverageReply{}, err
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceScopedIndexCoverageReply{}, err
	}
	base := p.reply(view.Database(), st, 0)
	qualified := cohortComplete(cohort)
	out := seam.PalaceScopedIndexCoverageReply{Database: base.Database, Scope: "eligible", Archive: archive,
		Generation: base.Generation, Cohort: base.Cohort, ConfigRevision: base.ConfigRevision, State: base.State,
		BuiltAt: base.BuiltAt, CohortQualified: qualified, Memories: base.Memories, Archived: base.Archived,
		Foundational: base.Foundational, Missing: base.Missing, LegacyUnrecorded: base.LegacyUnrecorded, NonFinite: base.NonFinite}
	if qualified {
		out.Embedded, out.EmbeddedArchived = &base.Embedded, &base.EmbeddedArchived
		out.CoveragePercent, out.OtherCohorts = base.CoveragePercent, base.OtherCohorts
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceScopedIndexCoverageReply{}, err
	}
	if p.log != nil {
		p.log.Debug("palace scoped coverage completed", "module", string(seam.ModulePalaceIndexCoverage), "op", op, "database", coverageLogIdentifier(view.Database()),
			"generation", st.generation.Sequence, "config_revision", configRevision, "archive", archive,
			"eligible", out.Memories, "cohort_qualified", qualified, "missing", out.Missing, "elapsed_ms", st.rebuildMillis)
	}
	if err := ctx.Err(); err != nil {
		return seam.PalaceScopedIndexCoverageReply{}, err
	}
	return out, nil
}
