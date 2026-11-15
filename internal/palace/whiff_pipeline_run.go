// ported from the earlier implementation's whiff_pipeline.go
// ported 2026-09-21
// Named split of whiff_pipeline.go at a function boundary for the
// 300-line file limit: this file carries one run's private state and the ordered
// candidate gates (whiffRun, newRun, record, appendCandidateDecisions, evaluate,
// admit, authorityStages, claimsFor), and whiff_pipeline.go carries the order
// itself. Same header, same seam adaptation and same divergences: see
// whiff_pipeline.go. What is added here and stated nowhere else is the View
// lifetime: one View per database, acquired at most once per run and released by
// release() when Run returns, so nothing is held past its Generation.
package palace

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffCandidateKey identifies one memory across a whole run. Memory ids are
// unique only inside one database, so the database is half of the identity — the
// same rule the cross-database recall page follows.
type whiffCandidateKey struct {
	database string
	memoryID int64
}

// whiffRun is one Run's private state. It is built on Run's stack and never
// escapes, so nothing in it needs a lock of its own; the only object it shares
// with anyone is the caller-owned habituation stage, which is internally
// synchronized, and the Views it borrows, which are immutable once published.
type whiffRun struct {
	ctx         context.Context
	source      ProjectionSource
	log         *slog.Logger
	redundancy  *ContextRedundancyStage
	habituation *WhiffHabituationStage
	promptShape string
	observation *WhiffObservation

	// degraded is installed only when segmentation reported a dead or failed
	// embedder. Non-nil means broad retrieval is not trusted at all and only
	// exact anchors may be admitted.
	degraded *WhiffDegradedStage

	// views, claims and bodies resolve the database-local authority view and the
	// candidate text. A View is acquired at most ONCE per database per run and
	// released by release(), so the whole run resolves supersession, duplicates
	// and candidate bodies against exactly one Generation per database — the same
	// guarantee recall gets by taking one claims snapshot for its two stages.
	// A database whose View could not be acquired is cached as absent so one
	// refusal is not retried once per segment.
	views         map[string]View
	claims        map[string][]ClassedSemanticEdge
	claimFailures map[string]bool

	// candidate holds the candidate-major decisions in evaluation order. They
	// are appended after the prompt-scoped ones so the receipt reads in the
	// order the pipeline actually ran, matching whiff_shadow.go's ordering.
	candidate []WhiffDecision
}

func (p *WhiffPipeline) newRun(ctx context.Context, observation *WhiffObservation, modelContext, prompt string) *whiffRun {
	run := &whiffRun{
		ctx:           ctx,
		source:        p.source,
		log:           p.log,
		redundancy:    NewWhiffRedundancyStage(modelContext, p.contextEmbedders()...),
		habituation:   p.Habituation,
		promptShape:   whiffPromptShape(prompt),
		observation:   observation,
		views:         make(map[string]View, len(p.databases)),
		claims:        make(map[string][]ClassedSemanticEdge, len(p.databases)),
		claimFailures: make(map[string]bool, len(p.databases)),
	}
	if run.habituation == nil {
		run.habituation = NewWhiffHabituationStage(run.promptShape)
	}
	if observation.Degraded {
		// The stage marks the observation degraded on construction, so the
		// marker survives even when every candidate is suppressed and no
		// decision of its own is ever produced.
		run.degraded = NewWhiffDegradedStage(observation)
	}
	return run
}

// release ends every borrow this run took. Run defers it, so a View is never
// held past the call that acquired it, whatever path Run returns by.
func (r *whiffRun) release() {
	for _, view := range r.views {
		if view != nil {
			view.Release()
		}
	}
	r.views = nil
}

func (r *whiffRun) record(decision WhiffDecision) {
	r.candidate = append(r.candidate, decision)
}

// appendCandidateDecisions puts the candidate-major receipts after the
// prompt-scoped ones, so the stream reads in the order the pipeline ran.
func (r *whiffRun) appendCandidateDecisions(prompt []WhiffDecision) []WhiffDecision {
	return append(prompt, r.candidate...)
}

// evaluate runs one candidate through the ordered candidate gates and reports
// whether every gate it reached explicitly admitted it. Evaluation stops at the
// first suppression: later gates did not run, and recording them would claim a
// ruling nobody made.
func (r *whiffRun) evaluate(candidate *WhiffCandidate, margin *WhiffMarginStage, authority *AuthorityWhiffStage) bool {
	// Degraded first. When the embedder is gone, a high fused score is not
	// evidence of anything, so nothing but an exact anchor may proceed to a gate
	// that would weigh one.
	if r.degraded != nil {
		if decision := r.degraded.Evaluate(candidate); !r.admit(decision) {
			return false
		}
	}

	// The score floor and its one bypass. Cheapest real admission rule, so it
	// runs before any gate that costs a graph snapshot or an embed.
	if decision := (ExactAnchorRescueStage{}).Evaluate(candidate); !r.admit(decision) {
		return false
	}

	// Context redundancy, now asked about the ANSWER rather than the query.
	if decision := r.redundancy.Evaluate(candidate); !r.admit(decision) {
		return false
	}

	// AUTHORITY RESOLVES BEFORE PACKING. A nil stage cannot happen for a
	// candidate that came out of this cohort, and the landed stage fails closed
	// on one anyway rather than admitting an unresolved record.
	if decision := authority.Evaluate(candidate); !r.admit(decision) {
		return false
	}

	// THE AMBIGUOUS-MARGIN GATE IS SCORE-SCOPED, AND EXACT ANCHORS BYPASS IT.
	//
	// WhiffMarginStage asks whether the score has a unique leader on its arm;
	// an exact tie is ambiguous. An exact
	// anchor was never admitted on score — whiff_anchor_rescue.go admits it
	// without consulting one, whiff_degraded.go records Applied=0 for it, and
	// whiff_token_pack.go admits it in a branch that never reads Score. Feeding
	// it to a gate whose first act is `c.Score < threshold` would suppress every
	// rare identifier the anchor path exists to surface. Anchors are therefore
	// skipped here, exactly as they are skipped by every other score-reading
	// gate in this family.
	//
	// The cohort the gate was built from is the segment's FULL retrieved set,
	// not the survivors: a runner-up removed by an earlier gate was still close
	// enough to confuse retrieval, and pretending otherwise would manufacture a
	// clear winner out of an ambiguous query. That is the fail-closed direction.
	if !candidate.ExactAnchor {
		if decision := margin.Evaluate(candidate); !r.admit(decision) {
			return false
		}
	}

	// Habituation last, because it RECORDS what it admits. Anything earlier
	// would record candidates that a later gate then threw away.
	//
	// KNOWN AND ACCEPTED IMPRECISION: a candidate suppressed only by the pack
	// quota has already been recorded here as shown, so an identical next prompt
	// habituates it. That follows from the landed stage's own
	// admission-is-shown semantics (whiff_habituation.go), and it errs toward
	// silence, which is the direction this engine is required to err in.
	return r.admit(r.habituation.EvaluateWithContext(r.promptShape, "", candidate))
}

// admit records one ruling and reports whether it admitted.
func (r *whiffRun) admit(decision WhiffDecision) bool {
	r.record(decision)
	return decision.Admit
}

// authorityStages builds one database-local authority stage per database
// represented in the cohort. The authority projections are database-local by
// construction (see whiff_authority.go): a cohort mixing two databases would
// compare node refs minted from two different id spaces.
func (r *whiffRun) authorityStages(cohort []WhiffCandidate) map[string]*AuthorityWhiffStage {
	byDatabase := make(map[string][]WhiffCandidate)
	for _, candidate := range cohort {
		byDatabase[candidate.Database] = append(byDatabase[candidate.Database], candidate)
	}
	stages := make(map[string]*AuthorityWhiffStage, len(byDatabase))
	for database, candidates := range byDatabase {
		stages[database] = NewAuthorityWhiffStage(candidates, r.claimsFor(database))
	}
	return stages
}

// claimsFor snapshots one database's authored authority claims, at most once per
// run. Caching is not an optimization: it is what stops two segments of one
// prompt resolving the same supersession against two different graphs. The
// the earlier implementation read engine.authorityClaims() under the engine's lock; this reads the
// already-acquired View's edges through the one claim lift the crosslink owner
// declares, and a refused View yields no claims rather than a
// fabricated empty graph presented as authority.
func (r *whiffRun) claimsFor(database string) []ClassedSemanticEdge {
	if claims, cached := r.claims[database]; cached {
		return claims
	}
	var claims []ClassedSemanticEdge
	view := r.viewFor(database)
	if view != nil {
		authority, _, skipped, err := GraphAndAuthorityClaims(r.ctx, database, view)
		if err != nil {
			r.claimFailures[database] = true
			r.log.Warn("whiff_claims", "module", string(seam.ModulePalaceToolFace), "db", database,
				"outcome", "failed", "cause_type", "claims_snapshot", "cause", whiffRetrievalCause(err))
		} else {
			claims = authority
		}
		if skipped > 0 {
			r.log.Debug("whiff_claims", "module", string(seam.ModulePalaceToolFace), "db", database,
				"claims", len(claims), "skipped", skipped)
		}
	}
	if view == nil {
		r.claimFailures[database] = true
	}
	r.claims[database] = claims
	return claims
}

// viewFor acquires one database's View at most once per run. A nil return is the
// honest answer for an unavailable database: the claims snapshot is then empty
// and the candidate body unread, and both are reported rather than inferred.
func (r *whiffRun) viewFor(database string) View {
	if view, cached := r.views[database]; cached {
		return view
	}
	var view View
	if r.source != nil && database != "" {
		acquired, err := r.source.AcquireView(r.ctx, database)
		if err != nil {
			r.log.Warn("whiff_view", "module", string(seam.ModulePalaceToolFace), "db", database,
				"outcome", "unavailable", "cause", whiffRetrievalCause(err))
		} else if acquired != nil {
			view = acquired
			r.log.Debug("whiff_view", "module", string(seam.ModulePalaceToolFace), "db", database,
				"gen_seq", acquired.Generation().Sequence, "gen_digest", whiffDigestPrefix(acquired.Generation().Digest))
		} else {
			r.log.Warn("whiff_view", "module", string(seam.ModulePalaceToolFace), "db", database,
				"outcome", "unavailable", "cause", "empty_view")
		}
	}
	r.views[database] = view
	return view
}

// bodyFor reads one candidate's content out of the same View its claims came
// from. The recall wire carries a bounded summary and never content, so this is
// where WhiffCandidate.Body comes from; an absent memory yields an empty body,
// which the redundancy gate already handles by falling back to the subject.
func (r *whiffRun) bodyFor(database string, id int64) string {
	view := r.viewFor(database)
	if view == nil {
		return ""
	}
	memory, ok := view.Memory(id)
	if !ok {
		return ""
	}
	return memory.Content
}

// whiffDigestPrefix is the short Generation digest the diagnostics lines carry.
// A prefix, never the whole digest, matching the recall module's own gen_digest
// field.
func whiffDigestPrefix(digest string) string {
	const prefix = 12
	if len(digest) <= prefix {
		return digest
	}
	return digest[:prefix]
}
