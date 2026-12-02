package palace

// recall_unit.go — Gormlin-native. The one canonical event each recall call
// writes (internal/diag's Unit), and the one each automatic whiff writes.
//
// A recall call is one unit, kind palace.recall, started by its entry point
// (RecallSingle, RecallMany, recallOnViews) and ended by the same function's
// defer once the page is shaped or the call has failed. It replaces the
// contract's recall_done line and the recall_admit and recall_gate lines that
// were a subset of it: what was asked, which embedding the dense arm had, how
// the gate ruled (as counts per reason, never one line per candidate), and how
// the call ended. Started under a whiff, its parent_unit_id is the whiff's
// unit, so one message's recalls are found from the whiff that asked them.
//
// A recall is a read: it commits nothing outside the projection, so its
// effect is observed when a page came back and none otherwise. A routine
// refusal (a malformed request the caller fixes) is INFO; a failure is ERROR
// through the unit's own severity rule.

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	recallUnitKind = "palace.recall"
	whiffUnitKind  = "palace.whiff"
)

// startRecallUnit begins one recall call's unit under whatever unit ctx
// carries. call names the entry point: single, many or views (the whiff's
// recall over Views it already holds).
func (s *RecallService) startRecallUnit(ctx context.Context, op, call string) (context.Context, *diag.Unit) {
	segment, hasSegment := recallSegmentFrom(ctx)
	ctx, unit := diag.StartUnit(ctx, s.log, diag.UnitSpec{Kind: recallUnitKind, Module: seam.ModulePalaceRecall})
	ctx = withRecallCorpusReceipt(ctx) // corpus_source, corpus_build_ms, changed_memories (recall_corpus_next.go)
	unit.Set("call", call)
	unit.Set("recall_op", op)
	if hasSegment {
		// The whiff's matched_terms entries name the same index ("s<n>"), so a
		// memory hit in two segments joins to the recall each came from.
		unit.Set("segment", segment.index)
		unit.Set("segment_kind", segment.kind)
		ctx = context.WithValue(ctx, recallSegmentKey{}, nil)
	}
	return ctx, unit
}

// recallSegment names the whiff segment a recall serves.
type recallSegment struct {
	index int
	kind  string
}

type recallSegmentKey struct{}

// withRecallSegment marks ctx as one whiff segment's recall. Only the recall
// unit started directly under it reads the mark: the unit's own ctx drops it,
// so nothing the recall calls in turn claims the segment.
func withRecallSegment(ctx context.Context, segment WhiffSegment) context.Context {
	return context.WithValue(ctx, recallSegmentKey{}, recallSegment{index: segment.Index, kind: string(segment.Kind)})
}

func recallSegmentFrom(ctx context.Context) (recallSegment, bool) {
	segment, ok := ctx.Value(recallSegmentKey{}).(recallSegment)
	return segment, ok
}

// recordRecallAdmission records what stage 0 admitted. Query text never
// reaches the event; its size does.
func recordRecallAdmission(unit *diag.Unit, normalized recallNormalized, databases int) {
	unit.Set("databases", databases)
	unit.Set("limit", normalized.Limit)
	unit.Set("archive", normalized.Filter.Archive)
	unit.Set("intent", string(normalized.Intent))
	unit.Set("text_bytes", len(normalized.Query))
	if normalized.IntentWarning != "" {
		// The caller sent an intent recall does not know; current recall ran.
		// The caller fixes that, so it is a field of the event, not a warning.
		unit.Set("intent_defaulted", "unrecognized_authority_intent")
	}
}

// recordRecallGate counts the relevance gate's rulings: accepted, rejected,
// and how many candidates each reason code decided.
func recordRecallGate(unit *diag.Unit, gate RelevanceGateResult) {
	accepted := 0
	for _, decision := range gate.Decisions {
		if decision.Accepted {
			accepted++
		}
		unit.Count("gate."+decision.ReasonCode, 1)
	}
	unit.Count("gate.accepted", int64(accepted))
	unit.Count("gate.rejected", int64(len(gate.Decisions)-accepted))
}

// recallDone records how the call ended. stage names where a failure
// happened (the contract's failure names: recall_stage_failed,
// recall_page_failed, projection_unavailable); the cause itself is the
// returned error, which the unit keeps typed.
func recallDone(unit *diag.Unit, database string, count int, method, reason, outcome, stage string) {
	if database != "" {
		unit.Set("db", database)
	}
	unit.Set("count", count)
	if method != "" {
		unit.Set("search_method", method)
	}
	if reason != "" {
		unit.Set("gate_reason", reason)
	}
	switch outcome {
	case "completed":
		unit.SetOutcome(seam.UnitOutcomeCompleted)
		unit.SetEffect(seam.EffectObserved)
	case "refused":
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.Set("refusal", stage)
		unit.SetEffect(seam.EffectNone)
	default:
		// The outcome (failed, cancelled, timeout) comes from the returned
		// error. Nothing outside the projection was touched.
		unit.Set("failed_at", stage)
		unit.SetEffect(seam.EffectNone)
	}
}

// recordQueryEmbedding records which embedding the dense arm had: none
// configured, a failure (by its typed cause), or a vector under a profile.
func recordQueryEmbedding(unit *diag.Unit, state string, profile seam.PalaceEmbeddingProfile, err error) {
	unit.Set("embedding", state)
	if profile.ConfigRevision != 0 {
		unit.Set("profile_revision", profile.ConfigRevision)
	}
	if err == nil {
		return
	}
	attrs := embedErrorAttrs(err)
	for i := 0; i+1 < len(attrs); i += 2 {
		unit.Set("embedding_"+attrs[i].(string), attrs[i+1])
	}
}

// embedErrorAttrs names an embedding failure by its typed cause rather than
// by its Go type. An untyped error is named by its text, redacted before it
// is bounded so a truncation can never leave a fragment of a credential.
func embedErrorAttrs(err error) []any {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return []any{"error_code", string(typed.Code), "error_cause", typed.UnderlyingCause.Type}
	}
	safe, _ := diag.RedactText(err.Error())
	return []any{"error", boundRunes(safe, 256)}
}

// boundRunes cuts s to at most n bytes on a rune boundary.
func boundRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
