package palacerecall

// evidence.go — the per-candidate retrieval provenance rulings 57 and 64
// require. Same header as family.go; a named split at a function boundary for
// CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance. Behavioral reference: quarry
// internal/agent/tools/palace/palace_memory_recall.go:33-44 put score, rank,
// database, scope and gate_reason_code on each result and published NO per-arm
// evidence at all, which is the gap this file closes.
//
// ★ WHAT "ARM" IS, AND WHY IT IS NOT COMPOSED HERE.
// Ruling 57: whiff provenance "names the arm" — `dense`|`lexical`|`anchor` —
// because "`[?]` is asserting 'unknown' when the pipeline knows; that violates
// 'show state, never assert an unobserved state'." The same reasoning applies to
// a recall page read directly: a caller that can see three arms ran and cannot
// see which one admitted a candidate is being handed an unobservable ranking.
//
// The arm reported here is READ OFF THE GATE'S OWN DECISION, not re-derived from
// the evidence numbers. internal/palace/recall_gate.go's DecideRelevance tests
// anchor, then dense, then lexical and returns the first that accepts, publishing
// that decision per candidate as PalaceRecallItem.GateReasonCode. This file maps
// that one published value to the arm vocabulary and nothing else:
//
//	passed_exact_anchor -> anchor
//	passed_dense_floor  -> dense
//	passed_bm25f_floor  -> lexical
//
// So the arm this reports is by construction the arm the gate accepted by — the
// same precedence internal/palace/whiff_arm_evidence.go:63 applies on the whiff
// path, reached without re-testing a floor. Any other reason code (a rejected_*
// candidate, or a graph-expanded neighbour that carries no gate decision of its
// own, recall_page.go:127) yields an EMPTY arm: that is a genuinely unobserved
// state, and naming an arm for it would be the exact assertion ruling 57
// forbids.
//
// ★ MATCHED FIELDS, AND WHY THE NAME CHANGED.
// Ruling 64: "MatchedTerms means matched fields in v1. Amend the tool-face
// contract's 'the query terms actually found' to 'the fields the lexical arm
// matched (BM25FMatchedFields)'; rename the wire field to MatchedFields so the
// name is true. A per-term list is a later recall amendment." The value is copied
// verbatim from seam.PalaceRecallEvidence.BM25FMatchedFields — the one list the
// lexical arm actually publishes — under the name ruling 64 ordered. Nothing is
// parsed out of the query and no per-term list is invented.
//
// ★ THE ARM VOCABULARY IS DECLARED ONCE, IN internal/seam.
// Resolved 2026-09-22 (phase 2f): the request this file's earlier header recorded
// — "the right long-term home is one declaration in internal/seam that both sides
// import" — was granted by
// docs/claude-code-palace-2e-result-2026-09-22.md "Autonomous work still open"
// (internal/seam owner). internal/seam/palace_recall_arms.go now holds the three
// arm values, the six gate-reason codes and the lookup between them, and this
// leaf imports them. No string in this file is a second spelling of any of them:
// grepping internal/tools for the three quoted arm names, or for any of the six
// quoted gate-reason codes, returns no non-test hit.

import "github.com/jeffpierce/gormlin/internal/seam"

// candidateEvidence is one candidate's retrieval provenance. Rank, MemoryID and
// Database identify which item of the page this describes so a consumer never
// has to align two lists by position; GateReasonCode is copied so the arm and
// the decision it came from are readable together. No score appears here: the
// page already carries every number, and a second copy of a within-call fusion
// artifact is how two surfaces come to disagree about one call.
type candidateEvidence struct {
	Rank           int      `json:"rank"`
	MemoryID       int64    `json:"memory_id"`
	Database       string   `json:"database"`
	Arm            string   `json:"arm,omitempty"`
	GateReasonCode string   `json:"gate_reason_code,omitempty"`
	MatchedFields  []string `json:"matched_fields,omitempty"`
}

// candidateEvidenceOf builds one entry per page result, in the page's own order.
// An empty page yields an empty (non-nil) list rather than null, so a consumer
// reads "no candidates" rather than "no evidence was computed" — the same
// distinction the page's gate reason code draws for a successful no-answer.
func candidateEvidenceOf(page seam.PalaceRecallPage) []candidateEvidence {
	out := make([]candidateEvidence, 0, len(page.Results))
	for _, item := range page.Results {
		out = append(out, candidateEvidenceOfItem(item))
	}
	return out
}

func candidateEvidenceOfItem(item seam.PalaceRecallItem) candidateEvidence {
	entry := candidateEvidence{
		Rank:           item.Rank,
		MemoryID:       item.Memory.ID,
		Database:       item.Database,
		Arm:            seam.PalaceRecallArmOfGateReason(seam.PalaceRecallGate(string(item.GateReasonCode))),
		GateReasonCode: string(item.GateReasonCode),
	}
	if item.Evidence != nil && len(item.Evidence.BM25FMatchedFields) > 0 {
		// Copied: the page item belongs to the caller of the service, and this
		// entry must not alias a slice the page still owns.
		entry.MatchedFields = append([]string(nil), item.Evidence.BM25FMatchedFields...)
	}
	return entry
}

// The arm lookup itself is seam.PalaceRecallArmOfGateReason: one declaration for
// the three arms, the six gate-reason codes and the mapping between them, read by
// this leaf, by the whiff render order and by the hook. This file no longer holds
// a copy of any of them.
