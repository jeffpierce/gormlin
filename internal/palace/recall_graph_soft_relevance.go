package palace

// Provenance: ported from gormlin-app internal/palace/graph_soft_relevance.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md, stage 8 (graph expansion): "applies
// the soft-relevance gate, and admits a neighbour only with a path receipt
// that validates both at admission and at packing."
// contracts/catalog/palace-port-manifest.v1.md: "View readers replace engine
// maps; SoftRelDecision is declared here and imported by the crosslink
// owner's path receipts."
//
// Adaptation at the type seam: none beyond FusedCandidate's own adaptation
// (recall_fusion.go) — this file reads only FusedCandidate.Trace, never an
// Engine or a View, so it ports verbatim.
//
// BLOCKED ON ANOTHER LEAF (report this, do not stub it): RelationClassification,
// RelationClassificationNeutral/Exclusionary/Annotative and LookupRelationType
// are contracts/catalog/palace-crosslink.v1.md's frozen relation-registry
// types (graph_relation_registry.go -> internal/palace/graph_relation_registry.go,
// ruling 20/35/40). This file will not compile until that leaf lands them;
// nothing here redeclares or stubs them, since a stub would silently diverge
// from the crosslink owner's one definition.

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SoftRelRelationClass is the graph gate's name for the registry's relation
// classification. It is an alias, not a second vocabulary that can drift from
// graph_relation_registry.go.
type SoftRelRelationClass = RelationClassification

const (
	SoftRelClassNeutral      SoftRelRelationClass = RelationClassificationNeutral
	SoftRelClassExclusionary SoftRelRelationClass = RelationClassificationExclusionary
	SoftRelClassAnnotative   SoftRelRelationClass = RelationClassificationAnnotative
)

// SoftRelOutcome is the result of this gate's decision. Delegated means the
// candidate remains in Candidates, but a later lifecycle stage must still
// decide whether it belongs in the final result set.
type SoftRelOutcome string

const (
	SoftRelOutcomeAdmitted  SoftRelOutcome = "admitted"
	SoftRelOutcomeRejected  SoftRelOutcome = "rejected"
	SoftRelOutcomeDelegated SoftRelOutcome = "delegated"
)

// The three ACCEPTANCE rules are internal/seam/palace_recall_arms.go's
// PalaceRecallGate* strings, referenced rather than respelled: this gate publishes
// the same three decisions stage 6's gate does, over the same arms, and a local
// literal here was the third copy of them (docs/claude-code-palace-2f-result-
// 2026-09-22.md records this file as one of the three still open). The REJECTION
// and THRESHOLD rules below are this gate's own vocabulary — no arm rejects "for
// lack of query evidence" and no arm names a threshold — so they stay literals
// here, which is where their one declaration belongs.
const (
	SoftRelRuleExactAnchor        = seam.PalaceRecallGatePassedExactAnchor
	SoftRelRuleDenseFloor         = string(seam.PalaceRecallGatePassedDenseFloor)
	SoftRelRuleBM25FFloor         = seam.PalaceRecallGatePassedBM25FFloor
	SoftRelRuleNoQueryEvidence    = "rejected_no_query_evidence"
	SoftRelRuleBelowQueryFloor    = "rejected_below_query_floor"
	SoftRelRuleDelegateHard       = "delegated_hard_relation"
	SoftRelThresholdExactAnchor   = "exact_anchor_presence"
	SoftRelThresholdDenseFloor    = "dense_raw_cosine_floor"
	SoftRelThresholdBM25FFloor    = "bm25f_raw_score_floor"
	SoftRelThresholdNoEvidence    = "no_numeric_threshold_available"
	SoftRelThresholdNumericFloors = "dense_or_bm25f_floor"
	SoftRelThresholdDelegated     = "not_applicable_delegated"
)

// SoftRelNeighbor is the only graph information this gate consumes. The
// candidate's Trace must describe evidence for that candidate against the
// current query. A relation or a connected seed is never evidence by itself.
//
// RelationClass is optional for callers that only have the relation label;
// ClassifySoftRelRelation supplies the conservative default. Unknown labels
// are neutral and therefore still require independent query evidence.
type SoftRelNeighbor struct {
	Candidate     FusedCandidate
	RelationType  string
	RelationClass SoftRelRelationClass
}

// SoftRelEvidence records every query signal consulted for one decision.
// Present flags distinguish an observed zero from an absent arm. No field is
// derived from graph topology, access frequency, edge strength, or citation
// fanout.
type SoftRelEvidence struct {
	Sources        []string `json:"sources"`
	ExactAnchor    bool     `json:"exact_anchor"`
	DensePresent   bool     `json:"dense_present"`
	DenseRawCosine float64  `json:"dense_raw_cosine,omitempty"`
	BM25FPresent   bool     `json:"bm25f_present"`
	BM25FScore     float64  `json:"bm25f_score,omitempty"`
}

// SoftRelThresholds records the numeric floors applied to raw query evidence.
// The floors are copied from the query-level relevance gate so this graph
// gate cannot silently create a second calibration policy.
type SoftRelThresholds struct {
	DenseFloor float64 `json:"dense_floor"`
	BM25FFloor float64 `json:"bm25f_floor"`
}

// SoftRelDecision is an explainable decision for exactly one expanded
// neighbor. Every input neighbor receives one decision, including hard
// relations delegated to the lifecycle stage.
type SoftRelDecision struct {
	ID               int64                `json:"id"`
	RelationType     string               `json:"relation_type"`
	RelationClass    SoftRelRelationClass `json:"relation_class"`
	Outcome          SoftRelOutcome       `json:"outcome"`
	Rule             string               `json:"rule"`
	Evidence         SoftRelEvidence      `json:"evidence"`
	Thresholds       SoftRelThresholds    `json:"thresholds"`
	AppliedThreshold string               `json:"applied_threshold"`
}

// SoftRelResult contains the candidates not rejected by this gate and a
// same-order decision record for every input. Candidates with Outcome
// delegated are intentionally present for the later lifecycle stage.
type SoftRelResult struct {
	Candidates []FusedCandidate  `json:"candidates"`
	Decisions  []SoftRelDecision `json:"decisions"`
}

// GateSoftRelNeighbors admits a soft neighbor only when that neighbor has
// independent exact-anchor, raw dense, or raw BM25F evidence for the query.
// It evaluates each neighbor independently rather than calling the batch
// relevance gate, whose cross-candidate ambiguity rule is not appropriate for
// proving evidence on one graph node.
//
// Hard lifecycle relations are returned with a delegated decision. This is a
// deliberate pass-through, not an assertion that the final result should
// contain them: exclusionary and annotative admission belongs to the graph
// stage. The function preserves input order and does not mutate its input.
func GateSoftRelNeighbors(neighbors []SoftRelNeighbor) SoftRelResult {
	result := SoftRelResult{
		Decisions: make([]SoftRelDecision, 0, len(neighbors)),
	}
	for _, neighbor := range neighbors {
		candidate := neighbor.Candidate
		class := softrelNormalizeClass(neighbor.RelationClass)
		if class == "" {
			class = ClassifySoftRelRelation(neighbor.RelationType)
		}
		decision := SoftRelDecision{
			ID:            relevanceCandidateID(candidate),
			RelationType:  neighbor.RelationType,
			RelationClass: class,
			Thresholds: SoftRelThresholds{
				DenseFloor: RelevanceDenseFloor,
				BM25FFloor: RelevanceBM25FFloor,
			},
			Evidence: SoftRelEvidence{
				Sources: make([]string, 0, 3),
			},
		}

		if softrelHardClass(class) {
			decision.Outcome = SoftRelOutcomeDelegated
			decision.Rule = SoftRelRuleDelegateHard
			decision.AppliedThreshold = SoftRelThresholdDelegated
			result.Candidates = append(result.Candidates, candidate)
			result.Decisions = append(result.Decisions, decision)
			continue
		}

		admitted, evidence, rule, threshold := softrelEvaluateEvidence(candidate)
		decision.Evidence = evidence
		decision.Rule = rule
		decision.AppliedThreshold = threshold
		if admitted {
			decision.Outcome = SoftRelOutcomeAdmitted
			result.Candidates = append(result.Candidates, candidate)
		} else {
			decision.Outcome = SoftRelOutcomeRejected
		}
		result.Decisions = append(result.Decisions, decision)
	}
	if len(result.Candidates) == 0 {
		result.Candidates = nil
	}
	if len(result.Decisions) == 0 {
		result.Decisions = nil
	}
	return result
}

// ClassifySoftRelRelation reads classification from the relation registry.
// Unknown and derived-only labels intentionally remain neutral, so they cannot
// bypass the independent-evidence requirement by being treated as lifecycle
// edges. In particular, RelationReferences is a derived citation vocabulary,
// not an active registry relation or an authority claim.
func ClassifySoftRelRelation(relationType string) SoftRelRelationClass {
	definition, err := LookupRelationType(relationType)
	if err != nil {
		return SoftRelClassNeutral
	}
	return SoftRelRelationClass(definition.Classification)
}

func softrelNormalizeClass(class SoftRelRelationClass) SoftRelRelationClass {
	switch strings.ToLower(string(class)) {
	case "":
		// Empty means the caller supplied no class; let the relation label
		// provide the default classification.
		return ""
	case "soft", string(SoftRelClassNeutral):
		return SoftRelClassNeutral
	case string(SoftRelClassExclusionary), "hard_exclusionary":
		return SoftRelClassExclusionary
	case string(SoftRelClassAnnotative), "hard_annotative":
		return SoftRelClassAnnotative
	default:
		// An unrecognized explicit class is not allowed to bypass the
		// independent-evidence requirement.
		return SoftRelClassNeutral
	}
}

func softrelHardClass(class SoftRelRelationClass) bool {
	return class == SoftRelClassExclusionary || class == SoftRelClassAnnotative
}

func softrelEvaluateEvidence(candidate FusedCandidate) (bool, SoftRelEvidence, string, string) {
	evidence := SoftRelEvidence{Sources: make([]string, 0, 3)}
	trace := candidate.Trace
	if trace == nil {
		return false, evidence, SoftRelRuleNoQueryEvidence, SoftRelThresholdNoEvidence
	}

	if trace.Anchor != nil || trace.AnchorRank > 0 || trace.AnchorKind != "" {
		evidence.ExactAnchor = true
		evidence.Sources = append(evidence.Sources, "exact_anchor")
		return true, evidence, string(SoftRelRuleExactAnchor), SoftRelThresholdExactAnchor
	}

	if dense, present := relevanceDenseRawCosine(trace); present {
		evidence.DensePresent = true
		evidence.DenseRawCosine = dense
		evidence.Sources = append(evidence.Sources, "dense_raw_cosine")
		if relevanceAtLeast(dense, RelevanceDenseFloor) {
			return true, evidence, string(SoftRelRuleDenseFloor), SoftRelThresholdDenseFloor
		}
	}

	if lexical, present := relevanceBM25FScore(trace); present {
		evidence.BM25FPresent = true
		evidence.BM25FScore = lexical
		evidence.Sources = append(evidence.Sources, "bm25f_raw_score")
		if relevanceAtLeast(lexical, RelevanceBM25FFloor) {
			return true, evidence, string(SoftRelRuleBM25FFloor), SoftRelThresholdBM25FFloor
		}
	}

	if len(evidence.Sources) == 0 {
		return false, evidence, SoftRelRuleNoQueryEvidence, SoftRelThresholdNoEvidence
	}
	return false, evidence, SoftRelRuleBelowQueryFloor, SoftRelThresholdNumericFloors
}
