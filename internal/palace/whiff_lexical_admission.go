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
// Only meaningful words count toward the 2: stopwords and 1-2 char tokens are\n// dropped first (whiff_stopwords.go; gormlin_bugs:54 live, "it,you,the" passed).\n// An all-stopword match is rejected as stopword_terms_only.\n//\n// Every decision logs one INFO line, bounded per run (whiffAdmissionLogCap) and
// carrying at most whiffAdmissionLogTerms query terms of whiffAdmissionTermRunes
// runes each: terms are the operator's own short query tokens, never a body.
package palace

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rules a whiff admission decision reports. Stable log values.
const (
	whiffRuleExactAnchor          = "exact_anchor"
	whiffRuleDenseFloor           = "dense_floor"
	whiffRuleMultiField           = "multi_field"
	whiffRuleMultiTerm            = "multi_term"
	whiffRuleSingleTermNeedsDense = "single_term_needs_dense"
	whiffRuleSingleTermDenseDown  = "single_term_dense_unavailable"
	whiffRuleTermsUnobserved      = "single_field_terms_unobserved"
	whiffRuleStopwordsOnly        = "stopword_terms_only"
	whiffRuleArmUnobserved        = "arm_unobserved"
)

const (
	whiffAdmissionLogCap    = 32
	whiffAdmissionLogTerms  = 8
	whiffAdmissionTermRunes = 32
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

// admitWhiffCandidate applies whiffLexicalAdmission to one page item and logs
// the decision at INFO, at most whiffAdmissionLogCap lines per run.
func (p *WhiffPipeline) admitWhiffCandidate(run *whiffRun, item seam.PalaceRecallItem, arm WhiffArm,
	denseDown bool, segment int) bool {
	evidence := item.Evidence
	if evidence == nil {
		evidence = &seam.PalaceRecallEvidence{}
	}
	admitted, rule := whiffLexicalAdmission(arm, evidence, denseDown)
	terms, dropped := whiffMeaningfulTerms(evidence.BM25FMatchedTerms)
	run.admissionLogs++
	switch {
	case run.admissionLogs <= whiffAdmissionLogCap:
		p.log.Info("whiff_admission", "module", string(seam.ModulePalaceToolFace),
			"memory", fmt.Sprintf("%s:%d", item.Database, item.Memory.ID),
			"arm", string(arm), "arms", whiffEvidenceArms(evidence), "admitted", admitted, "rule", rule,
			"matched_term_count", len(terms), "dropped_stopwords", dropped,
			"matched_fields", evidence.BM25FMatchedFields,
			"matched_terms", whiffBoundedTerms(terms),
			"dense_degraded", denseDown, "segment", segment)
	case run.admissionLogs == whiffAdmissionLogCap+1:
		p.log.Info("whiff_admission_log_capped", "module", string(seam.ModulePalaceToolFace),
			"cap", whiffAdmissionLogCap, "cause", "per_message_log_bound",
			"note", "later decisions this message are enforced but not logged")
	}
	return admitted
}

// whiffEvidenceArms names every arm that published evidence for the item.
func whiffEvidenceArms(evidence *seam.PalaceRecallEvidence) string {
	arms := make([]string, 0, 3)
	if evidence.AnchorKind != "" {
		arms = append(arms, "anchor")
	}
	if evidence.DenseRawCosine != 0 {
		arms = append(arms, fmt.Sprintf("dense(%.3f)", evidence.DenseRawCosine))
	}
	if evidence.BM25FScore != 0 {
		arms = append(arms, fmt.Sprintf("lexical(%.3f)", evidence.BM25FScore))
	}
	return strings.Join(arms, "+")
}

// whiffBoundedTerms caps the logged term list and each term's length.
func whiffBoundedTerms(terms []string) []string {
	if len(terms) > whiffAdmissionLogTerms {
		terms = terms[:whiffAdmissionLogTerms]
	}
	out := make([]string, len(terms))
	for i, term := range terms {
		if utf8.RuneCountInString(term) > whiffAdmissionTermRunes {
			term = string([]rune(term)[:whiffAdmissionTermRunes])
		}
		out[i] = term
	}
	return out
}
