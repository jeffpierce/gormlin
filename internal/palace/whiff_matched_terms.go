package palace

// whiff_matched_terms.go — Gormlin-native. The whiff unit's matched_terms
// field: which query terms the lexical arm matched for each admission
// decision, so the 2026-11-22 "stronger lexer + logging" ruling still lets an
// operator see why a lexical candidate was admitted or refused.
//
// One entry per decision: "s<segment> <db>#<id> <arm> <rule> <verdict>=<terms>".
// The memory is written <db>#<id>, not the usual <db>:<id>: internal/diag
// redacts every field, and "api_key:7" for a database named api_key (a valid
// name, store.go validName) reads to it as a credential assignment, so the id
// would be erased while the decision counted as recorded. An entry is
// recorded only when diag's redaction leaves it byte-for-byte as written.
// The segment index is the same one the segment's palace.recall unit carries,
// so a memory hit again in a later segment joins to the recall that found it.
// A term recall derived from a credential-shaped span of the segment's text is
// written as "<redacted>" (whiff_sensitive_terms.go), counted in
// matched_terms_protected.
//
// The fields are bounded the way the old whiff_admission lines were: at most
// whiffMatchedTermsEntries decisions per run, at most whiffMatchedTermsPerEntry
// terms per decision, each term cut to whiffMatchedTermRunes runes. A unit
// field holds at most 512 bytes (internal/diag), so the entries are packed
// whole into matched_terms, matched_terms_2 … up to whiffMatchedTermsFields
// fields of whiffMatchedTermsFieldBytes each. An entry is never cut: a decision
// that fits nowhere, including one whose multibyte entry is larger than a whole
// field, is counted in matched_terms_omitted, and matched_terms_recorded plus
// matched_terms_omitted is every decision that matched a term. Terms are the
// operator's own short query tokens after stopwords are dropped, never a
// memory body.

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

// whiffAdmissionSource is what a decision's entry needs from the segment it
// came from: the segment's index (the recall unit for the same segment carries
// it too, so the two join) and which of its terms may not be logged
// (whiff_sensitive_source.go).
type whiffAdmissionSource struct {
	segment   int
	sensitive map[string]struct{}
	// contained protects, as well, any term inside a sensitive token: set
	// when the segment's text cannot be placed in the prompt, so a cut
	// fragment of a credential is not recognisable by its exact token.
	contained bool
	// all protects every term: the prompt's sensitivity is uncertain.
	all bool
	// queryTerms is how many distinct meaningful words the segment's query
	// has (whiff_lexical_admission.go's one-word-query rule).
	queryTerms int
}

// recordWhiffMatchedTerms adds one admission decision to the run's
// matched_terms fields. Decisions whose lexical evidence matched no meaningful
// term add nothing: there is no term to show. Every decision that has terms is
// either recorded whole or counted in matched_terms_omitted.
func recordWhiffMatchedTerms(run *whiffRun, source whiffAdmissionSource, item seam.PalaceRecallItem, arm WhiffArm,
	rule string, admitted bool, terms []string) {
	if run == nil || len(terms) == 0 {
		return
	}
	unit := diag.UnitFrom(run.ctx)
	verdict := "refused"
	if admitted {
		verdict = "admitted"
	}
	// Protect first, on the whole list, then bound what is left.
	shown, protected := protectWhiffTerms(terms, source)
	if protected > 0 {
		unit.Count("matched_terms_protected", int64(protected))
	}
	entry := fmt.Sprintf("s%d %s#%d %s %s %s=%s", source.segment, item.Database, item.Memory.ID, arm, rule, verdict,
		strings.Join(whiffBoundedTerms(shown), "+"))
	if !run.matchedTerms.add(entry) {
		unit.Count("matched_terms_omitted", 1)
		return
	}
	unit.Count("matched_terms_recorded", 1)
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
// the entry cap is reached, the entry alone is larger than a field (a long
// multibyte entry can be), diag's redaction would change it, or no field has
// room. An entry is never cut or altered.
func (m *whiffMatchedTerms) add(entry string) bool {
	if m.entries >= whiffMatchedTermsEntries || !whiffFieldFits(entry) {
		return false
	}
	if n := len(m.fields); n > 0 && whiffFieldFits(m.fields[n-1]+"; "+entry) {
		m.fields[n-1] += "; " + entry
	} else if n < whiffMatchedTermsFields {
		m.fields = append(m.fields, entry)
	} else {
		return false
	}
	m.entries++
	return true
}

// whiffFieldFits reports whether field is within the field budget and is
// left exactly as written by the redaction the unit applies to every field,
// so what the event carries is what was recorded.
func whiffFieldFits(field string) bool {
	if len(field) > whiffMatchedTermsFieldBytes {
		return false
	}
	safe, _ := diag.RedactText(field)
	return safe == field
}

// whiffBoundedTerms caps a decision's term list and each term's length. Each
// term is also redacted on its own before it is cut, a second guard behind
// the span check: a term that still reads as a credential never reaches the
// field even when its span was not recognised.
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
