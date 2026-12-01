package palace

// Provenance: ported from the earlier implementation (2026-09-21). This is the
// "recall_pool.go" half of its recall file (split in two there as well; the
// 300-line file limit splits the pool
// predicate out): stage 0 admission, the stage-2 pool predicate and the
// stage-4 arm adapters. The stage composition that file also held is
// the join's recall.go, which names every named split for the 300-line bound
// (recall_stages.go, recall_page.go, recall_page_many.go); each split carries a
// header of its own.
//
// This file was itself 305 lines, five over the 300-line file limit. It is
// now split BY STAGE, never by line count, into two named files, each
// carrying this same header and the divergences it owns, with no behaviour
// change: this file keeps STAGE 0, admission and normalization; recall_pool.go carries STAGE 2, the pool
// predicate and its one View walk; recall_arms.go carries STAGE 4's arm adapters.
//
// Adaptation at the type seam: Engine/AllMemories/*Memory become View and
// EachMemory in ascending ID order over Memory values; the pool is
// map[int64]Memory plus the ascending-ID []Memory the corpus artifacts
// rebuild from. RecallOptions is seam.RecallOptions and is never redeclared
// here — RecallPoolFilter (recall_pool.go) is the pool predicate's
// own parameter, not a second copy of the request shape, and its documentation
// says so. Stage 0 itself normalizes only what the wire carries and acquires no
// View at all, so an invalid request never reads a snapshot.
//
// divergences:
//   - the archived+foundational exception at recall_v2.go:201 is not
//     ported; the explicit archive filter of
//     semantic retrieval wins, so a foundational memory the
//     operator archived stays out of an active-only pool and comes back under
//     archive=archived or archive=all. The predicate that implements it, and
//     the two divergences that belong to it and to the arm adapters, are stated
//     in recall_pool.go and recall_arms.go, which carry this same header.

import (
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallProjectionName is the ProjectionName assigned to this pipeline.
const recallProjectionName = "recall"

// ScorerVersionRecallV2 is the one scorer version this pipeline can produce.
// The older composite scorer is not ported: Gormlin has no legacy scorer to
// roll back to, so there is no per-call scorer dispatch.
const ScorerVersionRecallV2 = "palace-recall-v2"

// Scope warnings, ported verbatim from the earlier RecallSingleScopeWarning
// and RecallManyScopeWarning. They are repeated on every item as well as on
// the page so a forwarded item cannot be detached from the warning.
const (
	RecallScopeWarningSingle = "scores and ranks are comparable only within this single call; do not compare across calls"
	RecallScopeWarningMulti  = "scores and ranks are globally fused across the requested databases; do not compare with a single-database recall"
)

// recallNormalized is stage 0's output: a validated request reduced to the
// values every later stage reads. Vector and Cohort are filled by stage 0's
// embedding capture in recall.go, not here.
type recallNormalized struct {
	Query          string
	Limit          int
	RequestedLimit int
	LimitClamped   bool
	Filter         RecallPoolFilter
	Opts           seam.RecallOptions
	Intent         AuthorityIntent
	IntentWarning  string
}

func recallLimitAdjustment(normalized recallNormalized) *seam.PalaceLimitAdjustment {
	if !normalized.LimitClamped {
		return nil
	}
	return &seam.PalaceLimitAdjustment{Parameter: "limit", Requested: normalized.RequestedLimit, Applied: normalized.Limit}
}

// recallNormalize is stage 0, admission. It validates the request and
// normalizes every bound before any View is acquired, so an invalid request is
// ERR-PROTOCOL-UNQUALIFIED with no snapshot read at all. A caller sending
// limit 0 gets the default rather than an empty page; an out-of-range limit is
// clamped to the nearest allowed value and reported by the service.
func recallNormalize(opts seam.RecallOptions) (recallNormalized, error) {
	out := recallNormalized{Opts: opts}
	// The query bound and the blank/UTF-8 rules match the semantic surface
	// exactly (semantic_validation.go's validSemanticQuery), which is what the
	// contract means by "at most 4096 UTF-8 bytes, matching the semantic
	// surface": the two read surfaces must not disagree about what a valid
	// query is.
	if len(opts.Query) > seam.PalaceRecallMaxQueryBytes {
		return out, projectionRefused("The recall query text is longer than the allowed maximum.", "recall_query_too_long")
	}
	if !utf8.ValidString(opts.Query) {
		return out, projectionRefused("The recall query text is not valid UTF-8.", "recall_query_not_utf8")
	}
	if strings.TrimSpace(opts.Query) == "" {
		return out, projectionRefused("A recall request needs query text.", "recall_query_empty")
	}
	out.Query = opts.Query

	out.Limit = opts.Limit
	out.RequestedLimit = opts.Limit
	if out.Limit == 0 {
		out.Limit = seam.PalaceRecallDefaultLimit
	}
	if out.Limit < seam.PalaceRecallMinLimit {
		out.Limit = seam.PalaceRecallMinLimit
		out.LimitClamped = opts.Limit != 0
	} else if out.Limit > seam.PalaceRecallMaxLimit {
		out.Limit = seam.PalaceRecallMaxLimit
		out.LimitClamped = true
	}

	archive := opts.Archive
	if archive == "" {
		archive = seam.PalaceRecallArchiveActive
	}
	switch archive {
	case seam.PalaceRecallArchiveActive, seam.PalaceRecallArchiveArchived, seam.PalaceRecallArchiveAll:
	default:
		return out, projectionRefused("The recall archive filter is not one of active, archived or all.", "recall_archive_invalid")
	}
	out.Filter = RecallPoolFilter{Archive: string(archive)}
	out.Intent = AuthorityIntent(opts.AuthorityIntent)
	if out.Intent == "" {
		out.Intent = DefaultAuthorityIntent
	} else if out.Intent.Validate() != nil {
		out.Intent = DefaultAuthorityIntent
		out.IntentWarning = "Unrecognized authority intent; current recall was used."
		if opts.GraphExpand {
			out.IntentWarning = "Unrecognized authority intent; current recall was used and graph expansion was skipped."
		}
	}

	if opts.GraphTopN < 0 {
		return out, projectionRefused("The recall graph seed count cannot be negative.", "recall_graph_top_n_invalid")
	}
	return out, nil
}

// recallNormalizeDatabases validates a multi-database call's explicit name
// list. Nothing enumerates the catalog: an empty list is a refusal, not a
// licence to read everything, and a duplicate name is a refusal rather than a
// database counted twice in one global fusion.
func recallNormalizeDatabases(databases []string) ([]string, error) {
	if len(databases) == 0 {
		return nil, projectionRefused("A multi-database recall must name its databases explicitly.", "recall_databases_empty")
	}
	if len(databases) > seam.PalaceRecallMaxDatabases {
		return nil, projectionRefused("A multi-database recall names more databases than the allowed maximum.", "recall_databases_too_many")
	}
	seen := make(map[string]struct{}, len(databases))
	out := make([]string, 0, len(databases))
	for _, name := range databases {
		if !validName(name) {
			return nil, projectionRefused("A multi-database recall named an invalid database.", "recall_database_invalid")
		}
		if _, repeat := seen[name]; repeat {
			return nil, projectionRefused("A multi-database recall named the same database twice.", "recall_database_duplicate")
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out, nil
}
