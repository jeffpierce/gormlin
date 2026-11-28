package palace

// whiff_matched_terms.go — Gormlin-native. The whiff unit's matched_terms
// field: which query terms the lexical arm matched for each admission
// decision, so the 2026-11-22 "stronger lexer + logging" ruling still lets an
// operator see why a lexical candidate was admitted or refused.
//
// The field is bounded the way the old whiff_admission lines were: at most
// whiffMatchedTermsEntries decisions per run, at most whiffMatchedTermsPerEntry
// terms per decision, each term redacted and then cut to whiffMatchedTermRunes
// runes. A unit field holds at most 512 bytes (internal/diag), so the entries
// are packed whole into matched_terms, matched_terms_2 … up to
// whiffMatchedTermsFields fields of whiffMatchedTermsFieldBytes each; a
// decision that fits nowhere is counted in matched_terms_omitted, never cut.
// Terms are the operator's own short query tokens after stopwords are
// dropped, never a memory body.

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	whiffMatchedTermsEntries  = 32
	whiffMatchedTermsPerEntry = 8
	whiffMatchedTermRunes     = 32
	whiffMatchedTermsFields   = 4
	// Under internal/diag's 512-byte field bound, so no entry is cut there.
	whiffMatchedTermsFieldBytes = 500
)

// recordWhiffMatchedTerms adds one admission decision to the run's
// matched_terms field. Decisions whose lexical evidence matched no meaningful
// term add nothing: there is no term to show.
func recordWhiffMatchedTerms(run *whiffRun, item seam.PalaceRecallItem, arm WhiffArm, rule string,
	admitted bool, terms []string) {
	if run == nil || len(terms) == 0 {
		return
	}
	unit := diag.UnitFrom(run.ctx)
	verdict := "refused"
	if admitted {
		verdict = "admitted"
	}
	entry := boundRunes(fmt.Sprintf("%s:%d %s %s %s=%s", item.Database, item.Memory.ID, arm, rule, verdict,
		strings.Join(whiffBoundedTerms(terms), "+")), whiffMatchedTermsFieldBytes)
	if !run.matchedTerms.add(entry) {
		unit.Count("matched_terms_omitted", 1)
		return
	}
	for i, field := range run.matchedTerms.fields {
		key := "matched_terms"
		if i > 0 {
			key = fmt.Sprintf("matched_terms_%d", i+1)
		}
		unit.Set(key, field)
	}
}

// whiffMatchedTerms packs decision entries whole into at most
// whiffMatchedTermsFields fields of at most whiffMatchedTermsFieldBytes.
type whiffMatchedTerms struct {
	entries int
	fields  []string
}

// add places entry in the last field, or in a new one, and reports false when
// the entry cap is reached or no field has room.
func (m *whiffMatchedTerms) add(entry string) bool {
	if m.entries >= whiffMatchedTermsEntries {
		return false
	}
	if n := len(m.fields); n > 0 && len(m.fields[n-1])+len("; ")+len(entry) <= whiffMatchedTermsFieldBytes {
		m.fields[n-1] += "; " + entry
	} else if n < whiffMatchedTermsFields {
		m.fields = append(m.fields, entry)
	} else {
		return false
	}
	m.entries++
	return true
}

// whiffBoundedTerms caps a decision's term list and each term's length,
// redacting each term before it is cut so a truncation never leaves a
// fragment of a credential someone typed into a prompt.
func whiffBoundedTerms(terms []string) []string {
	if len(terms) > whiffMatchedTermsPerEntry {
		terms = terms[:whiffMatchedTermsPerEntry]
	}
	out := make([]string, len(terms))
	for i, term := range terms {
		safe, _ := diag.RedactText(term)
		if utf8.RuneCountInString(safe) > whiffMatchedTermRunes {
			safe = string([]rune(safe)[:whiffMatchedTermRunes])
		}
		out[i] = safe
	}
	return out
}
