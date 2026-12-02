package palacecontext

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// whiffContextMaxHits is the previous-turn query's own named share: at most
// this many hits the current message's own query did not already show. It
// is fixed, like every class of palace's hit budget (whiff_hit_budget.go):
// it never takes an own hit's slot, and slots the own query leaves empty are
// not lent to it (adedb8f64 lent them; w2ctx review C3). Its hits also have
// their own envelope byte budget (previous_turn_envelope.go). At most
// palace.WhiffSecondaryMaxHits of the share come from sessions/handoff.
// (tools/whiffeval: 5 added nothing over 3 on the labeled conversations and
// injected 15 more memories.)
const whiffContextMaxHits = 3

// contextWhiff is what the previous-turn query added to one turn's whiff, for
// the receipt.
type contextWhiff struct {
	used          bool
	bytes         int
	hits          int
	considered    int
	alreadyShown  int // its hits the own query already showed
	droppedShare  int // its new hits past whiffContextMaxHits or the secondary cap
	degradedCause string
	elapsedMS     int64
}

// runWhiffQueries runs the current message's own query (req.Prompt, empty
// when the message carries no topic) on own and, when the previous turn is
// known, that turn's query (req.ContextQuery) on previous, a pipeline of its
// own so its habituation is asked about its own topic. The own observation
// is returned untouched; the previous-turn hits it does not already hold
// come back separately, in their share, to render below it. With no own
// query the previous-turn observation stands in for the own one (status,
// degradation). The queries run at the same time so the second adds no wait
// of its own to the turn; ownDone is called when the own query has ended.
func runWhiffQueries(ctx context.Context, own, previous *palace.WhiffPipeline, req WhiffRequest, secondary []string, ownDone func()) (palace.WhiffObservation, []palace.WhiffRenderedHit, contextWhiff) {
	stats := contextWhiff{bytes: req.ContextBytes}
	var extra palace.WhiffObservation
	var wg sync.WaitGroup
	if req.ContextQuery != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started := time.Now()
			// Its embedding failures are a supplement's: INFO, never a WARN
			// of the turn's (palace.WithSupplementEmbedding, w2ctx2 C2).
			extra = previous.Run(palace.WithSupplementEmbedding(ctx), req.ContextQuery, "")
			stats.elapsedMS = time.Since(started).Milliseconds()
		}()
	}
	var observation palace.WhiffObservation
	if req.Prompt != "" {
		observation = own.Run(ctx, req.Prompt, "")
	}
	ownDone()
	wg.Wait()
	if req.ContextQuery == "" {
		return observation, nil, stats
	}
	stats.used, stats.considered = true, extra.Considered
	if extra.Degraded {
		stats.degradedCause = extra.DegradedCause
	}
	if req.Prompt == "" {
		// The previous turn's observation stands in for the missing own one
		// on the receipt (considered, budget, stage timings) only. Its
		// payload and degradation stay the previous turn's: its Truncated and
		// TruncatedCount in the own payload told the model whiffs_truncated
		// and omitted_count 16-26 for a query that never ran and cut a stub at
		// the bound (w2ctx2 review a3), and its degradation must not fail the
		// turn as an own whiff failure would (stats.degradedCause).
		observation = extra
		observation.Payload = palace.WhiffPayload{}
		observation.Degraded, observation.DegradedCause = false, ""
	}
	added := contextOnlyHits(observation.Payload.Hits, extra.Payload.Hits, secondary, &stats)
	stats.hits = len(added)
	return observation, added, stats
}

// contextOnlyHits is up to whiffContextMaxHits hits of extra that own does
// not already hold, in extra's order, at most palace.WhiffSecondaryMaxHits of
// them from the secondary databases. Own's hits are never counted against
// the share: it is the previous turn's own.
func contextOnlyHits(own, extra []palace.WhiffRenderedHit, secondary []string, stats *contextWhiff) []palace.WhiffRenderedHit {
	secondaryHits := 0
	var added []palace.WhiffRenderedHit
	for _, hit := range extra {
		same := func(h palace.WhiffRenderedHit) bool { return h.Database == hit.Database && h.MemoryID == hit.MemoryID }
		switch {
		case slices.ContainsFunc(own, same):
			stats.alreadyShown++
			continue
		case slices.ContainsFunc(added, same):
			continue
		case len(added) == whiffContextMaxHits,
			slices.Contains(secondary, hit.Database) && secondaryHits >= palace.WhiffSecondaryMaxHits:
			stats.droppedShare++
			continue
		}
		if slices.Contains(secondary, hit.Database) {
			secondaryHits++
		}
		added = append(added, hit)
	}
	return added
}
