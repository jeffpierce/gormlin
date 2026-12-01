// Automatic-whiff lexical admission (gormlin_bugs:54, Jeff's ruling of
// 2026-11-22: "stronger lexer + logging"). Recall's own gate admits a lexical
// candidate at BM25F >= 1.0, and explicit palace recall keeps that gate
// unchanged. An AUTOMATIC whiff is stricter: a candidate admitted by the lexical
// arm alone (whiffArmEvidence reported WhiffArmLexical, so its dense cosine,
// if any, is below RelevanceDenseFloor) is kept only when it matched at least 2
// distinct query terms. Jeff amended the rule at 14:26 PT the same day, "Two+
// distinct words, full stop": matching in 2+ fields no longer counts, because
// gormlin:33 (one of the two original noise cases) carries "GPT" in BOTH its
// subject and content. A single term, in any number of fields (one shared
// proper noun, e.g. "GPT"), needs the dense arm to have
// returned it above its own floor, which by construction makes it a dense-arm
// candidate, so here it is rejected; with the dense arm degraded the rejection
// names that. Dense and exact-anchor candidates keep their admission.
//
// Only meaningful words count toward the 2: stopwords and 1-2 char tokens are\n// dropped first (whiff_stopwords.go; gormlin_bugs:54 live, "it,you,the" passed).\n// An all-stopword match is rejected as stopword_terms_only.\n//\n// Every decision is counted on the whiff's one unit event (whiff_unit.go):
// admitted or refused, and by the rule that decided it, so a message's
// admissions read as one histogram instead of one line per candidate. The
// terms each decision matched stay visible as the event's bounded
// matched_terms field (whiff_matched_terms.go).
package palace

import (
	"slices"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rules a whiff admission decision reports. Stable log values.
const (
	whiffRuleExactAnchor          = "exact_anchor"
	whiffRuleDenseFloor           = "dense_floor"
	whiffRuleMultiField           = "multi_field"
	whiffRuleMultiTerm            = "multi_term"
	whiffRuleSingleTermNeedsDense = "single_term_needs_dense"
	whiffRuleSingleTermSubject    = "single_term_subject"
	whiffRuleSingleTermDenseDown  = "single_term_dense_unavailable"
	whiffRuleTermsUnobserved      = "single_field_terms_unobserved"
	whiffRuleStopwordsOnly        = "stopword_terms_only"
	whiffRuleArmUnobserved        = "arm_unobserved"
)

// whiffLexicalAdmission decides whether one gated candidate may become an
// automatic whiff candidate, and names the rule that decided it. denseDown is
// true when the page reports a degradation, i.e. the dense arm could not run.
func whiffLexicalAdmission(arm WhiffArm, evidence *seam.PalaceRecallEvidence, denseDown bool) (bool, string) {
	switch arm {
	case WhiffArmAnchor:
		return true, whiffRuleExactAnchor
	case WhiffArmDense:
		return true, whiffRuleDenseFloor
	case WhiffArmLexical:
	default:
		// Unchanged pass-through: an unobserved arm carries score 0 and the
		// later stages already suppress it (whiff_arm_evidence.go).
		return true, whiffRuleArmUnobserved
	}
	// Only meaningful words count: stopwords and 1-2 char tokens are dropped
	// (whiff_stopwords.go), so "it/you/the" never makes a multi_term match.
	terms, _ := whiffMeaningfulTerms(evidence.BM25FMatchedTerms)
	if len(terms) >= 2 {
		return true, whiffRuleMultiTerm
	}
	if len(evidence.BM25FMatchedTerms) == 0 {
		// The lexical arm cleared but published no term list: the count is
		// unknown, so the candidate fails closed.
		return false, whiffRuleTermsUnobserved
	}
	if len(terms) == 0 {
		// Every matched term was a stopword; dense cannot rescue a lexical-only
		// candidate whose lexical evidence is all filler.
		return false, whiffRuleStopwordsOnly
	}
	if denseDown {
		return false, whiffRuleSingleTermDenseDown
	}
	return false, whiffRuleSingleTermNeedsDense
}

// admitWhiffCandidate applies whiffLexicalAdmission to one page item, counts
// the decision on the run's unit and adds its matched terms to the unit's
// bounded matched_terms field (whiff_matched_terms.go).
func (p *WhiffPipeline) admitWhiffCandidate(run *whiffRun, source whiffAdmissionSource, item seam.PalaceRecallItem,
	arm WhiffArm, denseDown bool) bool {
	evidence := item.Evidence
	if evidence == nil {
		evidence = &seam.PalaceRecallEvidence{}
	}
	admitted, rule := whiffLexicalAdmission(arm, evidence, denseDown)
	terms, dropped := whiffMeaningfulTerms(evidence.BM25FMatchedTerms)
	// A ONE-WORD QUERY has no second word to match. The two-word rule above
	// exists so one shared word in a long prompt ('GPT', gormlin_bugs:54)
	// cannot admit a memory; when that word is the whole of what the person
	// asked about and it names the memory's subject, the memory is the answer
	// (whiffs round 2: jeff:194 'Jeff's birthday is December 1' was refused
	// single_term_needs_dense for a birthday prompt, cosine 0.41).
	if !admitted && (rule == whiffRuleSingleTermNeedsDense || rule == whiffRuleSingleTermDenseDown) &&
		source.queryTerms == 1 && len(terms) == 1 && slices.Contains(evidence.BM25FMatchedFields, "subject") {
		admitted, rule = true, whiffRuleSingleTermSubject
	}
	recordWhiffMatchedTerms(run, source, item, arm, rule, admitted, terms)
	unit := diag.UnitFrom(run.ctx)
	if admitted {
		unit.Count("admission.admitted", 1)
	} else {
		unit.Count("admission.refused", 1)
	}
	unit.Count("admission."+rule, 1)
	if dropped > 0 {
		unit.Count("admission.dropped_stopwords", int64(dropped))
	}
	return admitted
}
