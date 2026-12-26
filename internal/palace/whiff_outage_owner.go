package palace

// whiff_outage_owner.go — Gormlin-native (gormlin_bugs:545, gormlin:284 (3),
// Prime steer for simc attempt 4). An embedder outage used to WARN once per
// chat turn here: every whiff that lost context to it marked its unit event
// operator-actionable. The outage's one WARN now lives on the query-embedding
// episode of the in-package recall service (RecallService.embedFailing: WARN
// at the first failed query embedding, INFO "recall_recovered" at the first
// success). A whiff whose only lost causes belong to that episode -
// recall_degraded (recall's own stages warn for every dense-arm loss) and
// segmentation_degraded from a failed segmenter embedding, which this file
// reports into the episode - ends at INFO with its counts and lost_context as
// before, naming the owner. Nothing is hidden: every turn's unit event is
// still written with its causes, each failed request is an INFO receipt, and
// any other lost cause still marks the run operator-actionable.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const whiffOutageOwner = "palace.recall query embedding episode"

// queryEmbeddingOwner returns the recall service whose episode owns the
// outage WARN, or nil when there is none (another recall, or no embedder).
func (p *WhiffPipeline) queryEmbeddingOwner() *RecallService {
	rs, ok := p.recall.(*RecallService)
	if !ok || rs == nil || rs.embed == nil {
		return nil
	}
	return rs
}

// claimOutageOwner marks recall_degraded as owned by the recall episode.
func (p *WhiffPipeline) claimOutageOwner(report *whiffReport) {
	if p.queryEmbeddingOwner() != nil {
		report.owned = map[string]bool{"recall_degraded": true}
	}
}

// segmentationOutage reports a failed segmenter embedding into the episode.
func (p *WhiffPipeline) segmentationOutage(ctx context.Context, report *whiffReport, err error) {
	owner := p.queryEmbeddingOwner()
	if owner == nil || p.embedder == nil {
		return // no episode, or no embedder configured: the run keeps its own mark
	}
	unit := diag.UnitFrom(ctx)
	attrs := []any{"module", string(seam.ModulePalaceRecall), "trace_id", unit.TraceID(), "unit_id", unit.UnitID(),
		"mode", RetrievalModeDegradedNoEmbedding, "stage", "whiff_segmentation",
		"effect", "automatic context splits prompts by anchors only, and recall is keyword-only, until embeddings return",
		"cause", "whiff_segmentation_embedding_failed"}
	if err != nil {
		attrs = append(attrs, embedErrorAttrs(err)...)
	}
	attrs = append(attrs, outageDiscoveryAttrs(ctx, err)...)
	owner.embedFailing.Fail(owner.log, slog.LevelWarn, "embed", embedEpisode(err), "recall_degraded", attrs...)
	report.owned["segmentation_degraded"] = true
}

// embedEpisode names the outage episode err belongs to. Ollama's own notice
// reports ollamalocal.Cause (its WARN is written as INFO), so another cause
// after it is an episode of its own and warns.
func embedEpisode(err error) string {
	if ollamalocal.Is(err) {
		return ollamalocal.Cause
	}
	return ""
}

// lostOnlyToOwnedOutage reports whether every lost cause of the run is owned.
func (r *whiffReport) lostOnlyToOwnedOutage() bool {
	for _, cause := range r.order {
		if !r.owned[cause] {
			return false
		}
	}
	return len(r.order) > 0
}
