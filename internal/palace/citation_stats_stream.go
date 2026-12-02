package palace

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationStatsPage answers the whole-scope aggregate without building the
// posting index or any drift lists. Source and posting counts are scalar;
// only unique targets are retained, and those use the projection's existing
// lease. The output is one counts record, independent of posting volume.
func (s *citationServiceImpl) citationStatsPage(ctx context.Context, scope []string) (seam.PalaceCitationsReply, error) {
	p := s.projection
	started := time.Now()
	for attempt := 1; attempt <= citationProjectionReadAttempts; attempt++ {
		reply, err := s.readCitationStats(ctx, scope)
		if err != citationRebuildRetry {
			return reply, err
		}
		if attempt == citationProjectionReadAttempts {
			p.diagnostic("info", "projection_read", scope, nil, started, "refused", CauseProjectionStale,
				"attempt", attempt, "effect", "stopped_after_one_reread", "receipt", true)
			return seam.PalaceCitationsReply{}, citationInputsChangedError()
		}
		p.diagnostic("info", "projection_read", scope, nil, started, "retrying", "citation_inputs_changed",
			"attempt", attempt, "effect", "read_again_with_current_views", "receipt", true)
	}
	return seam.PalaceCitationsReply{}, citationInputsChangedError()
}

func (s *citationServiceImpl) readCitationStats(ctx context.Context, scope []string) (seam.PalaceCitationsReply, error) {
	p := s.projection
	gate, release, err := p.enterCitationRebuild(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer release()
	vocabulary, vocabularyLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer vocabularyLease.release()

	var views ViewSet
	if wide, ok := p.source.(interface {
		AcquireViewsUpTo(context.Context, []string, int) (ViewSet, error)
	}); ok {
		views, err = wide.AcquireViewsUpTo(ctx, scope, CitationMaxScopeDatabases)
	} else {
		views, err = p.source.AcquireViews(ctx, scope)
	}
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer views.Release()

	stats, err := p.countCitationStats(ctx, views, vocabulary)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	generations := views.Generations()
	current, currentLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer currentLease.release()
	if !sameScope(vocabulary, current) {
		return seam.PalaceCitationsReply{}, citationRebuildRetry
	}
	fresh, err := p.freshView(ctx, citationRequestView{scope: scope, generations: generations})
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	p.mu.RLock()
	discarded := gate.discarded
	p.mu.RUnlock()
	if !fresh || discarded {
		return seam.PalaceCitationsReply{}, citationRebuildRetry
	}
	return s.reply("stats", scope, generations, func(r *seam.PalaceCitationsReply) {
		r.Stats = &stats
	}), nil
}

func (p *citationProjection) countCitationStats(ctx context.Context, views ViewSet, vocabulary []string) (seam.PalaceCitationsStats, error) {
	lease := p.newCitationLease()
	defer lease.release()
	matcher, err := newCitationMatcher(ctx, vocabulary, func(entries, bytes int) error {
		return lease.reserve(ctx, entries, bytes)
	})
	if err != nil {
		return seam.PalaceCitationsStats{}, err
	}

	stats := seam.PalaceCitationsStats{Quarantined: string(CitationQuarantineNotObserved)}
	unique := make(map[MemoryRef]struct{})
	exists := func(ref MemoryRef) bool {
		view, ok := views.View(ref.Database)
		if !ok {
			return false
		}
		_, exists := view.Memory(ref.ID)
		return exists
	}
	for _, database := range views.Databases() {
		view, ok := views.View(database)
		if !ok {
			return seam.PalaceCitationsStats{}, projectionUnavailable("A named Palace database in the citation scope is unavailable.", CauseProjectionUnavailable)
		}
		var countErr error
		walkErr := view.EachMemory(ctx, func(memory Memory) bool {
			scratch := p.newCitationLease()
			defer scratch.release()
			source := MemoryRef{Database: database, ID: memory.ID}
			refs, ordered, err := resolveCitationWithMatcher(ctx, matcher, source, memory.Subject, memory.Content, exists, scratch)
			if err != nil {
				countErr = err
				return false
			}
			if memory.IsArchived {
				stats.ArchivedSources++
			}
			if len(ordered) != 0 {
				stats.Sources++
			}
			stats.Postings += len(ordered)
			stats.SelfRefsSkipped += refs.SelfRefs
			for _, target := range refs.Dangling {
				if _, inScope := views.View(target.Database); inScope {
					stats.Dangling++
				} else {
					stats.OutOfScope++
				}
			}
			for _, target := range ordered {
				if err := ctx.Err(); err != nil {
					countErr = err
					return false
				}
				if target.Database != database {
					stats.CrossDB++
				}
				if _, already := unique[target]; already {
					continue
				}
				// The matcher interns the database name in the vocabulary
				// lease; this charge covers the key and map growth.
				if err := lease.reserveScaled(ctx, 1, 1, 128); err != nil {
					countErr = err
					return false
				}
				unique[target] = struct{}{}
			}
			return true
		})
		if countErr != nil {
			return seam.PalaceCitationsStats{}, countErr
		}
		if walkErr != nil {
			return seam.PalaceCitationsStats{}, walkErr
		}
	}
	stats.Targets = len(unique)
	return stats, ctx.Err()
}
