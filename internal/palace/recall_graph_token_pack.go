package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 8: applies the soft-relevance gate, and admits a neighbour
// only with a path receipt that validates both at admission and at packing.
// graph_stage.go:210 calls PackXRankResults from this file, so it ports with
// the graph stage.
//
// Adaptation at the type seam: none — this file computes a JSON token budget
// over XRankResult/GraphPathReceipt values only, never an Engine or a View,
// so it ports verbatim.
//
// BLOCKED ON ANOTHER LEAF (report this, do not stub it): NodeRef and
// GraphPathReceipt/cloneGraphPathReceipt, the same authority-maintenance
// dependency recall_graph_rerank.go carries.

import (
	"encoding/json"
	"unicode"
	"unicode/utf8"
)

// GraphRankedItem is one already-ranked result. Body and Receipts are emitted
// as whole values: the packer never shortens either one. Rank is retained for
// the downstream audit trail, but the caller's item order is authoritative.
type GraphRankedItem struct {
	Identity string             `json:"identity"`
	Rank     int                `json:"rank"`
	Body     string             `json:"body"`
	Receipts []GraphPathReceipt `json:"receipts,omitempty"`
}

// GraphRankedBundle is the handoff from reranking to token packing. Items
// must already be in rank order; packing is a filter over that order, not a
// second ranking operation.
type GraphRankedBundle struct {
	Items []GraphRankedItem `json:"items"`
}

type GraphOmittedItem struct {
	Identity string `json:"identity"`
	Rank     int    `json:"rank"`
	Tokens   int    `json:"tokens"`
}

// GraphTruncationReport names every item omitted by the budget. An incomplete
// item list can therefore never be mistaken for a complete result set.
type GraphTruncationReport struct {
	Omitted []GraphOmittedItem `json:"omitted"`
	Count   int                `json:"count"`
}

// GraphPackedBundle carries explicit completeness state on every result.
// Complete and Truncated are both present on purpose; consumers must not
// infer completeness from item count or an empty omission list.
type GraphPackedBundle struct {
	Items        []GraphRankedItem      `json:"items"`
	UsedTokens   int                    `json:"used_tokens"`
	BudgetTokens int                    `json:"budget_tokens"`
	Status       string                 `json:"status"`
	FailureCause string                 `json:"failure_cause,omitempty"`
	WalkLimited  bool                   `json:"walk_limited"`
	WalkCapHits  []GraphExpansionCapHit `json:"walk_cap_hits,omitempty"`
	Complete     bool                   `json:"complete"`
	Truncated    bool                   `json:"truncated"`
	Truncation   *GraphTruncationReport `json:"truncation"`
	// EdgeClassCounts counts the edges offered to the walk per class name
	// (derived similar edges as "derived_similarity"); SimilarityState is
	// "ready" or why derived edges were absent. Set by recall stage 8.
	EdgeClassCounts map[string]int `json:"edge_class_counts,omitempty"`
	SimilarityState string         `json:"similarity_state,omitempty"`
	// SkippedArchived counts edges left out of the walk because an end is
	// archived and the recall is archive=active.
	SkippedArchived int `json:"skipped_archived,omitempty"`
}

// PackGraphRankedBundle packs complete items in caller-supplied order. An
// item that does not fit is omitted and later items are still considered, so
// every omission is reported without fragmenting an accepted item.
func PackGraphRankedBundle(bundle GraphRankedBundle, budget int) GraphPackedBundle {
	packed, err := packGraphRankedBundleChecked(bundle, budget)
	if err != nil {
		panic("palace: graph ranked item JSON encoding failed: " + err.Error())
	}
	return packed
}

func packGraphRankedBundleChecked(bundle GraphRankedBundle, budget int) (GraphPackedBundle, error) {
	if budget < 0 {
		budget = 0
	}

	packed := GraphPackedBundle{
		Items:        make([]GraphRankedItem, 0, len(bundle.Items)),
		BudgetTokens: budget,
		Status:       "completed",
		Complete:     true,
	}
	omitted := make([]GraphOmittedItem, 0)

	for _, item := range bundle.Items {
		encoded, err := json.Marshal(item)
		if err != nil {
			return GraphPackedBundle{}, err
		}
		tokens := graphMeasureTokens(string(encoded))
		if tokens <= budget-packed.UsedTokens {
			packed.Items = append(packed.Items, cloneGraphRankedItem(item))
			packed.UsedTokens += tokens
			continue
		}
		omitted = append(omitted, GraphOmittedItem{
			Identity: item.Identity,
			Rank:     item.Rank,
			Tokens:   tokens,
		})
	}

	if len(omitted) > 0 {
		packed.Complete = false
		packed.Truncated = true
		packed.Truncation = &GraphTruncationReport{Omitted: omitted, Count: len(omitted)}
	}
	return packed, nil
}

// PackXRankResults is the direct rerank-to-pack handoff. Bodies are supplied
// by the caller's result materializer; path receipts and rank metadata travel
// from XRankResult without being reinterpreted by the packer.
func PackXRankResults(results []XRankResult, bodies map[NodeRef]string, budget int) GraphPackedBundle {
	items := make([]GraphRankedItem, 0, len(results))
	for _, result := range results {
		items = append(items, GraphRankedItem{
			Identity: result.Ref.String(),
			Rank:     result.Rank,
			Body:     bodies[result.Ref],
			Receipts: cloneGraphPathReceipts(result.Receipts),
		})
	}
	return PackGraphRankedBundle(GraphRankedBundle{Items: items}, budget)
}

// GraphRankedItemTokenEstimate measures the exact compact JSON representation
// used for accounting. A marshal failure is unreachable for JSON-safe values;
// panicking is deliberate because returning zero would violate the budget.
func GraphRankedItemTokenEstimate(item GraphRankedItem) int {
	encoded, err := json.Marshal(item)
	if err != nil {
		panic("palace: graph ranked item JSON encoding failed: " + err.Error())
	}
	return graphMeasureTokens(string(encoded))
}

// graphMeasureTokens is a deterministic, model-independent lexical tokenizer.
// A contiguous Unicode letter/digit run is one token; punctuation and symbols
// are individual tokens; whitespace contributes zero.
func graphMeasureTokens(value string) int {
	tokens := 0
	inWord := false
	for len(value) > 0 {
		r, size := utf8.DecodeRuneInString(value)
		value = value[size:]
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if !inWord {
				tokens++
			}
			inWord = true
		case unicode.IsMark(r) && inWord:
		case unicode.IsSpace(r):
			inWord = false
		default:
			tokens++
			inWord = false
		}
	}
	return tokens
}

func cloneGraphRankedItem(item GraphRankedItem) GraphRankedItem {
	clone := item
	clone.Receipts = cloneGraphPathReceipts(item.Receipts)
	return clone
}

// cloneGraphPathReceipts clones a receipt slice element-wise via
// cloneGraphPathReceipt (singular), which is authority-maintenance's
// (graph_path_receipts.go) — declared there, not here.
func cloneGraphPathReceipts(receipts []GraphPathReceipt) []GraphPathReceipt {
	if receipts == nil {
		return nil
	}
	cloned := make([]GraphPathReceipt, len(receipts))
	for i, receipt := range receipts {
		cloned[i] = cloneGraphPathReceipt(receipt)
	}
	return cloned
}
