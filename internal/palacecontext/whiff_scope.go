package palacecontext

import (
	"context"
	"log/slog"
	"slices"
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
type WhiffRequest struct {
	ConversationID seam.OpaqueID
	Profile        string
	Primary        []string
	Secondary      []string
	Prompt         string
	Skip           func(database string, memoryID int64) bool
}

// ScopedWhiff reuses the composition root's recall service and Store-backed
// pipeline, limited to the databases this turn's routing resolved.
type ScopedWhiff interface {
	Whiff(context.Context, WhiffRequest) (palace.WhiffPayload, error)
}

type ScopedWhiffFunc func(context.Context, WhiffRequest) (palace.WhiffPayload, error)

func (f ScopedWhiffFunc) Whiff(ctx context.Context, req WhiffRequest) (palace.WhiffPayload, error) {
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
	return ScopedWhiffFunc(func(ctx context.Context, req WhiffRequest) (palace.WhiffPayload, error) {
		started := time.Now()
		primary, secondary, missing := whiffDatabases(ctx, store, req)
		pipeline := palace.NewWhiffPipeline(palace.WhiffPipelineConfig{
			Recall: recall, Source: store, Embedder: palace.NewStoreWhiffEmbedder(store),
			Databases: primary, Secondary: secondary, Log: log,
		})
		pipeline.Skip = req.Skip
		observation := pipeline.Run(ctx, req.Prompt, "")
		bytes := 0
		for _, hit := range observation.Payload.Hits {
			bytes += len(hit.Subject) + len(hit.Snippet)
		}
		log.Info("palace automatic whiff receipt", "module", "palace", "decision_point", "palace_context_whiff",
			"conversation_id", req.ConversationID, "profile", req.Profile,
			"databases", strings.Join(primary, ","), "secondary_databases", strings.Join(secondary, ","),
			"databases_left_out", strings.Join(missing, ","), "considered", observation.Considered,
			"admitted", len(observation.Payload.Hits), "dropped_over_quota", observation.Payload.TruncatedCount,
			"hit_bytes", bytes, "budget_max_hits", palace.WhiffMaxHits, "budget_secondary_hits", palace.WhiffSecondaryMaxHits,
			"degraded", observation.Degraded, "degraded_cause", observation.DegradedCause,
			"elapsed_ms", time.Since(started).Milliseconds())
		if err := ctx.Err(); err != nil {
			return observation.Payload, err
		}
		if observation.Degraded {
			return observation.Payload, WhiffDegraded(observation.DegradedCause)
		}
		return observation.Payload, nil
	})
}

// whiffDatabases adds the profile's extra databases to primary and keeps only
// names the catalog holds, within the View-set bound.
func whiffDatabases(ctx context.Context, store whiffStore, req WhiffRequest) (primary, secondary, missing []string) {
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
