package palacecontext

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// WhiffRequest is one turn's whiff: the prompt and every database the turn's
// routing names. Primary holds personal, about, project and shared; Secondary
// holds sessions and handoff, which share WhiffSecondaryMaxHits of the payload.
// Profile names the routing profile whose configured database list adds
// explicit extra databases (palace.profiles databases beyond the six roles).
// Skip reports a memory the session already showed on this topic.
// Prompt is the current message's own query, empty when it is too short to
// carry a topic. ContextQuery is the previous turn's bounded text
// (ContextBytes of it, from ContextSource); its hits fill their own share
// (runWhiffQueries) and ContextSkip is habituation for that query's topic.
// Empty on a conversation's first turn. A tool call's lookup asks its own cue
// in ContextQuery alone, with ContextSource "tool_call" (tool_context.go).
type WhiffRequest struct {
	ConversationID seam.OpaqueID
	Profile        string
	Primary        []string
	Secondary      []string
	Prompt         string
	ContextQuery   string
	ContextBytes   int
	ContextSource  string
	Skip           func(database string, memoryID int64) bool
	ContextSkip    func(database string, memoryID int64) bool
	Estimate       bool // the context meter's estimate: never counts toward a database's read-failure streak
}

// ScopedWhiff reuses the composition root's recall service and Store-backed
// pipeline, limited to the databases this turn's routing resolved.
type ScopedWhiff interface {
	Whiff(context.Context, WhiffRequest) (WhiffResult, error)
}

// WhiffResult is the current message's own payload and, after it, the hits
// only the previous-turn query found (rendered as previous_turn_whiffs, below
// the own hits, in their own share).
type WhiffResult struct {
	palace.WhiffPayload
	PreviousTurnHits []palace.WhiffRenderedHit
	// PreviousTurnDegradedCause is why the previous-turn query degraded (""
	// when it did not or did not run). It never fails the turn's own whiff.
	PreviousTurnDegradedCause string
}

type ScopedWhiffFunc func(context.Context, WhiffRequest) (WhiffResult, error)

func (f ScopedWhiffFunc) Whiff(ctx context.Context, req WhiffRequest) (WhiffResult, error) {
	return f(ctx, req)
}

// whiffRequestFor turns the resolved role scope into the whiff's database
// lists (gormlin_bugs:532: whiffs used to read the personal database only).
// personal is the turn's personal database, used when no role scope resolved.
func whiffRequestFor(scope seam.PalaceBootstrapScope, personal, profile string) WhiffRequest {
	if scope.Personal == "" {
		scope.Personal = personal
	}
	req := WhiffRequest{Profile: profile}
	for _, name := range []string{scope.Personal, scope.About, scope.Project, scope.Shared} {
		if name != "" && !slices.Contains(req.Primary, name) {
			req.Primary = append(req.Primary, name)
		}
	}
	for _, name := range []string{scope.Sessions, scope.Handoff} {
		if name != "" && !slices.Contains(req.Primary, name) && !slices.Contains(req.Secondary, name) {
			req.Secondary = append(req.Secondary, name)
		}
	}
	return req
}

// whiffStore is what NewStoreWhiff reads from the Store besides recall.
type whiffStore interface {
	palace.ProjectionSource
	ReadPalaceProfiles(context.Context) ([]seam.PalaceProfile, uint64, bool, error)
}

// NewStoreWhiff is the production whiff: one pipeline per turn over the turn's
// routed databases plus the profile's explicitly configured extra databases.
// A database the catalog does not hold is left out and named in the receipt,
// never allowed to fail the whole read.
func NewStoreWhiff(store *palace.Store, recall seam.PalaceRecallService, log *slog.Logger) ScopedWhiff {
	if log == nil {
		log = slog.Default()
	}
	streaks := &whiffDatabaseStreaks{}
	return ScopedWhiffFunc(func(ctx context.Context, req WhiffRequest) (WhiffResult, error) {
		started := time.Now()
		primary, secondary, extra, missing := whiffDatabases(ctx, store, req)
		pipeline := func(skip func(string, int64) bool, embedder palace.Embedder, log *slog.Logger) *palace.WhiffPipeline {
			p := palace.NewWhiffPipeline(palace.WhiffPipelineConfig{
				Recall: recall, Source: store, Embedder: embedder,
				Databases: primary, Secondary: secondary, Extra: extra, Log: log,
			})
			p.Skip = skip
			return p
		}
		// The previous turn's query adds no WARN to a turn, whether or not an
		// own query ran or embedded, and with both it adds no embedding
		// request to an outage either (whiff_context_outage.go).
		ownEmbed, previousEmbed := palace.NewStoreWhiffEmbedder(store), palace.NewStoreSupplementWhiffEmbedder(store)
		previousLog := slog.New(warnAsInfo{log.Handler()})
		outcome := newOwnEmbedOutcome()
		if req.Prompt != "" && req.ContextQuery != "" {
			ownEmbed, previousEmbed = ownEmbedder{ownEmbed, outcome}, afterOwnEmbedder{previousEmbed, outcome}
		}
		observation, previousHits, previous := runWhiffQueries(ctx, pipeline(req.Skip, ownEmbed, log),
			pipeline(req.ContextSkip, previousEmbed, previousLog), req, secondary, func() { outcome.settle(nil) })
		result := WhiffResult{WhiffPayload: observation.Payload, PreviousTurnHits: previousHits, PreviousTurnDegradedCause: previous.degradedCause}
		budget := observation.Budget
		// One INFO line per turn: what was searched, what each arm found, what
		// the budget kept and dropped and why, and where the time went. Ids
		// stay in the log (palace.whiff unit, DEBUG whiff_candidate), never here.
		log.Info("palace automatic whiff receipt", "module", "palace", "decision_point", "palace_context_whiff",
			"conversation_id", req.ConversationID, "profile", req.Profile,
			"databases", strings.Join(primary, ","), "secondary_databases", strings.Join(secondary, ","),
			"extra_databases", strings.Join(extra, ","), "databases_left_out", strings.Join(missing, ","),
			"considered", observation.Considered, "candidates_per_arm", whiffArmCounts(observation.Candidates),
			"admitted", len(observation.Payload.Hits), "hit_bytes", palace.WhiffHitBytes(observation.Payload),
			"budget_max_hits", budget.MaxHits, "budget_base_hits", budget.BaseHits, "budget_pull_in_hits", budget.PullInHits,
			"budget_extra_hits_per_database", budget.ExtraHitsPerDatabase, "budget_secondary_hits", budget.SecondaryHits,
			"dropped_over_quota", budget.DroppedOverQuota, "dropped_extra_budget", budget.DroppedExtraBudget,
			"dropped_pull_in_budget", budget.DroppedPullInBudget,
			"dropped_secondary_budget", budget.DroppedSecondaryBudget, "dropped_habituated", budget.DroppedHabituated,
			"pulled_in", budget.PulledIn, "pulled_in_shown", budget.PulledInShown,
			"degraded", observation.Degraded, "degraded_cause", observation.DegradedCause,
			"databases_failed", palace.WhiffDatabaseFailureText(observation.DatabaseFailures),
			"stage_ms", whiffStageCounts(observation.StageMillis),
			"own_query", req.Prompt != "", "context_used", previous.used, "context_source", req.ContextSource,
			"context_bytes", previous.bytes, "context_limit_bytes", seam.PalacePreviousTurnMaxBytes,
			"hits_from_context", previous.hits, "context_share_hits", whiffContextMaxHits,
			"context_considered", previous.considered, "context_already_shown", previous.alreadyShown,
			"context_dropped_share", previous.droppedShare, "context_degraded_cause", previous.degradedCause,
			"context_elapsed_ms", previous.elapsedMS, "elapsed_ms", time.Since(started).Milliseconds())
		if err := ctx.Err(); err != nil {
			return result, err
		}
		streaks.observe(ctx, log, req.ConversationID, streakUncounted(req), observation.DatabaseFailures, observation.DatabasesRead)
		if observation.Degraded {
			return result, WhiffDegraded(observation.DegradedCause)
		}
		return result, nil
	})
}

// whiffDatabases adds the profile's extra databases to primary and keeps only
// names the catalog holds, within the View-set bound. extra is the profile's
// additions that were kept, which bring their own share of the hit cap.
func whiffDatabases(ctx context.Context, store whiffStore, req WhiffRequest) (primary, secondary, extra, missing []string) {
	primary, secondary, missing = whiffRoutedDatabases(ctx, store, req)
	for _, name := range primary {
		if !slices.Contains(req.Primary, name) {
			extra = append(extra, name)
		}
	}
	return primary, secondary, extra, missing
}

// whiffArmCounts renders per-arm candidate counts as "anchor=3,dense=10".
func whiffArmCounts(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+strconv.Itoa(counts[key]))
	}
	return strings.Join(parts, ",")
}

// whiffStageCounts renders stage timings as "prepare=12,recall=9,..." (ms).
func whiffStageCounts(millis map[string]int64) string {
	counts := make(map[string]int, len(millis))
	for key, ms := range millis {
		counts[key] = int(ms)
	}
	return whiffArmCounts(counts)
}

func whiffRoutedDatabases(ctx context.Context, store whiffStore, req WhiffRequest) (primary, secondary, missing []string) {
	primary = append([]string(nil), req.Primary...)
	secondary = append([]string(nil), req.Secondary...)
	if req.Profile != "" && store != nil {
		if profiles, _, ready, err := store.ReadPalaceProfiles(ctx); err == nil && ready {
			for _, profile := range profiles {
				if profile.Name != req.Profile {
					continue
				}
				for _, name := range profile.Databases {
					if !slices.Contains(primary, name) && !slices.Contains(secondary, name) {
						primary = append(primary, name)
					}
				}
			}
		}
	}
	if store == nil {
		return primary, secondary, nil
	}
	known, err := store.DatabaseNames(ctx)
	if err != nil {
		return primary, secondary, nil
	}
	// A name the catalog lacks, or one past the View-set bound, is left out
	// and named; secondary names yield the bound to primary ones.
	keep := func(names []string, room int) []string {
		var out []string
		for _, name := range names {
			if slices.Contains(known, name) && len(out) < room {
				out = append(out, name)
			} else {
				missing = append(missing, name)
			}
		}
		return out
	}
	primary = keep(primary, palace.ProjectionMaxViewSetDatabases)
	secondary = keep(secondary, palace.ProjectionMaxViewSetDatabases-len(primary))
	return primary, secondary, missing
}
