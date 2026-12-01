package palace

// whiff_pipeline_finalize.go — Gormlin-native. Step 5½ of the whiff order:
// between the candidate gates and the pack. It ranks every survivor on one
// key (whiff_rank.go), lets the strongest hits pull in the memories they cite
// (graph neighbours), drops what the caller already showed on this topic and
// what is over the secondary databases' budget, and reports all of it on the
// run's unit. The pack stage is still the only enforcer of WhiffMaxHits.
//
// Archived memories never reach this point from recall (recall_pool.go drops
// them from the stage-2 pool every arm ranks over), and a pulled-in neighbour
// is read here and refused when archived, so an archived memory never takes a
// slot or a byte of the budget.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
)

const (
	// WhiffSecondaryMaxHits is how much of the payload the secondary
	// databases (sessions, handoff) may fill together: long letters and
	// summaries match many prompts on vocabulary alone.
	WhiffSecondaryMaxHits = 1
	// whiffPullSeeds is how many of the best-ranked hits may pull in the
	// memories they cite, whiffPullPerSeed how many each may pull, and
	// whiffPullDecay how far below its seed a neighbour ranks.
	whiffPullSeeds   = 3
	whiffPullPerSeed = 2
	whiffPullDecay   = 0.9
	whiffPullStage   = "graph_pull_in"
	whiffSkipStage   = "session_habituation"
	whiffBudgetStage = "secondary_budget"
)

// whiffCitation matches a written "<database>:<id>" citation, the Palace's
// citation form; only names the run actually searches are followed.
var whiffCitation = regexp.MustCompile(`\b([A-Za-z0-9][A-Za-z0-9_-]{0,63}):([0-9]{1,12})\b`)

// whiffBudgetReport is what the final order kept and dropped, for the unit.
type whiffBudgetReport struct {
	arms             map[WhiffArm]int
	pulledIn         int
	skipped          int
	secondaryDropped int
}

func (b *whiffBudgetReport) countArm(arm WhiffArm) {
	if b.arms == nil {
		b.arms = map[WhiffArm]int{}
	}
	name := arm
	if name == "" {
		name = "unknown"
	}
	b.arms[name]++
}

// finalize returns the ranked list the pack stage rules on.
func (p *WhiffPipeline) finalize(run *whiffRun, survivors []WhiffCandidate) []WhiffCandidate {
	run.orderWhiffSurvivors(survivors)
	survivors = append(survivors, run.pullCited(survivors, p.databases)...)
	run.orderWhiffSurvivors(survivors)
	kept := survivors[:0]
	secondary := 0
	for _, candidate := range survivors {
		if p.Skip != nil && p.Skip(candidate.Database, candidate.MemoryID) {
			run.budget.skipped++
			run.record(WhiffDecision{Stage: whiffSkipStage, Reason: WhiffReasonHabituated, Applied: WhiffAdmissionThreshold()})
			continue
		}
		if slices.Contains(p.secondary, candidate.Database) {
			if secondary >= WhiffSecondaryMaxHits {
				run.budget.secondaryDropped++
				run.record(WhiffDecision{Stage: whiffBudgetStage, Reason: WhiffReasonOverQuota, Applied: WhiffAdmissionThreshold()})
				continue
			}
			secondary++
		}
		kept = append(kept, candidate)
	}
	return kept
}

// pullCited follows the citations of the best-ranked survivors: the stored
// graph edges of the memory (View.OutEdges, which the citation-edge work
// populates) and the "<database>:<id>" references written in its body. A
// neighbour must be in a searched database, present, not archived, not already
// a survivor, and pass the authority stage on its own.
func (r *whiffRun) pullCited(survivors []WhiffCandidate, databases []string) []WhiffCandidate {
	have := make(map[whiffCandidateKey]bool, len(survivors))
	for _, c := range survivors {
		have[whiffCandidateKey{database: c.Database, memoryID: c.MemoryID}] = true
	}
	var pulled []WhiffCandidate
	for i := 0; i < len(survivors) && i < whiffPullSeeds; i++ {
		seed := survivors[i]
		taken := 0
		for _, ref := range r.citedBy(seed, databases) {
			if taken >= whiffPullPerSeed {
				break
			}
			if have[ref] {
				continue
			}
			view := r.viewFor(ref.database)
			if view == nil {
				continue
			}
			memory, ok := view.Memory(ref.memoryID)
			if !ok || memory.IsArchived {
				continue
			}
			neighbour := WhiffCandidate{Database: ref.database, MemoryID: ref.memoryID, Subject: memory.Subject,
				Body: memory.Content, Score: WhiffAdmissionThreshold(), SegmentIndex: seed.SegmentIndex}
			stage := NewAuthorityWhiffStage([]WhiffCandidate{neighbour}, r.claimsFor(ref.database))
			if decision := stage.Evaluate(&neighbour); !decision.Admit {
				r.record(WhiffDecision{Stage: whiffPullStage, Reason: decision.Reason, Applied: decision.Applied})
				continue
			}
			have[ref] = true
			taken++
			rank := r.ranks[whiffCandidateKey{database: seed.Database, memoryID: seed.MemoryID}]
			rank.score *= whiffPullDecay
			r.ranks[ref] = rank
			r.budget.pulledIn++
			r.record(WhiffDecision{Stage: whiffPullStage, Admit: true, Reason: WhiffReasonAdmittedThreshold, Applied: WhiffAdmissionThreshold()})
			pulled = append(pulled, neighbour)
		}
	}
	return pulled
}

// citedBy lists the seed's neighbours in a stable order: stored out-edges
// first, then written citations in body order.
func (r *whiffRun) citedBy(seed WhiffCandidate, databases []string) []whiffCandidateKey {
	var refs []whiffCandidateKey
	if view := r.viewFor(seed.Database); view != nil {
		for _, edge := range view.OutEdges(seed.MemoryID) {
			refs = append(refs, whiffCandidateKey{database: seed.Database, memoryID: edge.TargetID})
		}
	}
	for _, match := range whiffCitation.FindAllStringSubmatch(seed.Subject+"\n"+seed.Body, -1) {
		id, err := strconv.ParseInt(match[2], 10, 64)
		if err != nil || id <= 0 || !slices.Contains(databases, match[1]) {
			continue
		}
		if match[1] == seed.Database && id == seed.MemoryID {
			continue
		}
		refs = append(refs, whiffCandidateKey{database: match[1], memoryID: id})
	}
	return refs
}

// recordWhiffBudget writes the run's scope, per-arm candidate counts and what
// the budget kept and dropped onto the whiff unit (INFO at unit end).
func (p *WhiffPipeline) recordWhiffBudget(unit *diag.Unit, run *whiffRun, payload WhiffPayload) {
	if unit == nil {
		return
	}
	unit.Set("databases", strings.Join(p.databases, ","))
	unit.Set("secondary_databases", strings.Join(p.secondary, ","))
	unit.Set("budget_max_hits", WhiffMaxHits)
	unit.Set("budget_secondary_hits", WhiffSecondaryMaxHits)
	unit.Set("budget_snippet_runes", whiffBodySnippetMaxRunes)
	if run == nil {
		return
	}
	for arm, count := range run.budget.arms {
		unit.Count("candidates."+string(arm), int64(count))
	}
	bytes := 0
	for _, hit := range payload.Hits {
		bytes += len(hit.Subject) + len(hit.Snippet)
	}
	unit.Set("admitted", len(payload.Hits))
	unit.Set("hit_bytes", bytes)
	unit.Set("pulled_in", run.budget.pulledIn)
	unit.Set("dropped_habituated", run.budget.skipped)
	unit.Set("dropped_secondary_budget", run.budget.secondaryDropped)
	unit.Set("dropped_over_quota", payload.TruncatedCount)
}
