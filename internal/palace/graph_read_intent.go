package palace

// graph_read_intent.go — Gormlin-native. Jeff 2026-12-01 14:00 PT ("Hide on
// current"): palace graph context, expand and query called directly hide
// archived memories under intent=current (the default) and show them, marked
// archived, under intent=historical. Under current an archived memory is not
// returned, takes no cap and is not walked through. memory get is unaffected.

import "github.com/jeffpierce/gormlin/internal/seam"

// graphReadIntent normalizes a direct graph read's intent and says whether
// archived memories are hidden. An unknown intent is refused, not guessed.
func graphReadIntent(intent string) (string, bool, error) {
	switch AuthorityIntent(intent) {
	case "", AuthorityIntentCurrent:
		return string(AuthorityIntentCurrent), true, nil
	case AuthorityIntentHistorical:
		return string(AuthorityIntentHistorical), false, nil
	}
	return "", false, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever,
		"The Palace graph intent must be current or historical.", "graph_intent_invalid")
}

// graphQueryActiveEdges drops, under current intent, every row whose other end
// is archived, and returns how many it dropped. A self row and a missing end
// are kept: neither is an archived memory.
func graphQueryActiveEdges(engine *snapshotData, root int64, edges []*Edge, activeOnly bool) ([]*Edge, int) {
	if !activeOnly {
		return edges, 0
	}
	kept := edges[:0:0]
	for _, edge := range edges {
		other := edge.TargetID
		if other == root {
			other = edge.SourceID
		}
		if memory := engine.Memories[other]; memory != nil && other != root && memory.IsArchived {
			continue
		}
		kept = append(kept, edge)
	}
	return kept, len(edges) - len(kept)
}
