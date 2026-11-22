package palace

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestWhiffLexicalAdmissionRules pins gormlin_bugs:54's 2026-11-22 rule: a
// lexical-only automatic whiff needs 2+ fields or 2+ distinct terms; one term in
// one field is rejected, naming the dense arm's state. Dense and anchor stand.
func TestWhiffLexicalAdmissionRules(t *testing.T) {
	for _, row := range []struct {
		name      string
		arm       WhiffArm
		evidence  seam.PalaceRecallEvidence
		denseDown bool
		admit     bool
		rule      string
	}{
		{"anchor", WhiffArmAnchor, seam.PalaceRecallEvidence{AnchorKind: "path"}, false, true, whiffRuleExactAnchor},
		{"dense", WhiffArmDense, seam.PalaceRecallEvidence{DenseRawCosine: 0.7}, false, true, whiffRuleDenseFloor},
		// gormlin:33's shape: one shared noun in subject AND content. Jeff,
		// 2026-11-22 14:26 PT: "Two+ distinct words, full stop" -> rejected.
		{"one term in two fields", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"subject", "content"}, BM25FMatchedTerms: []string{"gpt"}}, false, false, whiffRuleSingleTermNeedsDense},
		{"two terms one field", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"content"}, BM25FMatchedTerms: []string{"gpt", "luna"}}, false, true, whiffRuleMultiTerm},
		{"one proper noun", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3, DenseRawCosine: 0.3,
			BM25FMatchedFields: []string{"subject"}, BM25FMatchedTerms: []string{"gpt"}}, false, false, whiffRuleSingleTermNeedsDense},
		{"one term, dense down", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"subject"}, BM25FMatchedTerms: []string{"gpt"}}, true, false, whiffRuleSingleTermDenseDown},
		// Live 0.1.205 noise: stopwords alone must not satisfy "2+ distinct words".
		{"stopwords only", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"subject", "content"}, BM25FMatchedTerms: []string{"it", "you", "the"}}, false, false, whiffRuleStopwordsOnly},
		{"stopwords plus one real word", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"content"}, BM25FMatchedTerms: []string{"it", "the", "gpt", "after"}}, false, false, whiffRuleSingleTermNeedsDense},
		{"stopwords plus two real words", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"content"}, BM25FMatchedTerms: []string{"it", "gpt", "the", "luna"}}, false, true, whiffRuleMultiTerm},
		{"terms unobserved", WhiffArmLexical, seam.PalaceRecallEvidence{BM25FScore: 3,
			BM25FMatchedFields: []string{"subject"}}, false, false, whiffRuleTermsUnobserved},
	} {
		t.Run(row.name, func(t *testing.T) {
			admit, rule := whiffLexicalAdmission(row.arm, &row.evidence, row.denseDown)
			if admit != row.admit || rule != row.rule {
				t.Fatalf("got (%v, %q), want (%v, %q)", admit, rule, row.admit, row.rule)
			}
		})
	}
}

func TestWhiffMeaningfulTermsDropsStopwords(t *testing.T) {
	kept, dropped := whiffMeaningfulTerms([]string{"it", "you", "i", "the", "after", "on", "tell", "not", "gpt", "luna"})
	if dropped != 8 || len(kept) != 2 || kept[0] != "gpt" || kept[1] != "luna" {
		t.Fatalf("kept=%v dropped=%d, want [gpt luna] dropped 8", kept, dropped)
	}
}

func TestBM25FEvidenceDistinctTermsAcrossFields(t *testing.T) {
	evidence := BM25FEvidence{
		MatchedFields: []string{FieldSubject, FieldContent},
		Fields: map[string]BM25FFieldEvidence{
			FieldSubject: {Terms: []string{"gpt"}},
			FieldContent: {Terms: []string{"gpt", "luna"}},
		},
	}
	got := evidence.DistinctTerms()
	if len(got) != 2 || got[0] != "gpt" || got[1] != "luna" {
		t.Fatalf("DistinctTerms = %v, want [gpt luna]", got)
	}
	if long := whiffBoundedTerms([]string{"abcdefghijklmnopqrstuvwxyz0123456789"}); len(long[0]) != whiffAdmissionTermRunes {
		t.Fatalf("bounded term = %q, want %d runes", long[0], whiffAdmissionTermRunes)
	}
}
