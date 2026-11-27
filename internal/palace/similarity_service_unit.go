package palace

// similarity_service_unit.go — the one terminal event of each similarity
// read. The service method owns the unit and ends it by defer after the reply
// is built (or the refusal decided), so the event says what the caller got.
// A read changes nothing durable: a served read is effect observed, a refusal
// effect none.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SimilarityNeighbors implements seam.PalaceSimilarityService.
func (s *SimilarityService) SimilarityNeighbors(ctx context.Context, in seam.PalaceSimilarityNeighborsRequest) (reply seam.PalaceSimilarityNeighborsReply, err error) {
	ctx, unit := diag.StartUnit(ctx, s.unitLog(), diag.UnitSpec{Kind: "palace.similarity.neighbors", Module: seam.ModulePalaceSimilarity})
	defer unit.End(&err)
	unit.Set("database", in.Database)
	unit.Set("memory_id", in.MemoryID)
	unit.Set("freshness", string(similarityNormalizeFreshness(in.Freshness)))
	unit.Set("limit", in.Limit)
	reply, err = s.neighbors(ctx, unit, in)
	if err == nil {
		unit.Set("total", reply.Total)
		unit.Set("returned", reply.Returned)
	}
	similaritySettleUnit(unit, reply.State, reply.Generation, err)
	return reply, err
}

// SimilarityStats implements seam.PalaceSimilarityService.
func (s *SimilarityService) SimilarityStats(ctx context.Context, in seam.PalaceSimilarityStatsRequest) (reply seam.PalaceSimilarityStatsReply, err error) {
	ctx, unit := diag.StartUnit(ctx, s.unitLog(), diag.UnitSpec{Kind: "palace.similarity.stats", Module: seam.ModulePalaceSimilarity})
	defer unit.End(&err)
	unit.Set("database", in.Database)
	unit.Set("freshness", string(similarityNormalizeFreshness(in.Freshness)))
	reply, err = s.stats(ctx, unit, in)
	if err == nil {
		unit.Set("sources", reply.Sources)
		unit.Set("records", reply.Records)
	}
	similaritySettleUnit(unit, reply.State, reply.Generation, err)
	return reply, err
}

func (s *SimilarityService) unitLog() *slog.Logger {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.log
}

// similaritySettleUnit names how a read ended. A caller defect
// (ERR-PROTOCOL-UNQUALIFIED), a stale generation and a projection that cannot
// serve right now (ERR-ROUTE-UNAVAILABLE: closed, rebuilding, over its memory
// bound) are typed refusals the caller is told about; they stay at INFO with
// their cause. Any other error is a failure, and its cause is derived from the
// returned error when End runs. Cancellation and timeout are derived there too.
func similaritySettleUnit(unit *diag.Unit, state string, generation seam.PalaceSimilarityGeneration, err error) {
	if err == nil {
		unit.Set("state", state)
		if state == string(ProjectionEmpty) {
			unit.SetOutcome(seam.UnitOutcomeNoop)
			unit.SetEffect(seam.EffectNone)
			return
		}
		unit.Set("generation_sequence", generation.Sequence)
		unit.SetOutcome(seam.UnitOutcomeCompleted)
		unit.SetEffect(seam.EffectObserved)
		return
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		return
	}
	switch typed.Code {
	case seam.CodeProtocolUnqualified, seam.CodeGenerationStale, seam.CodeRouteUnavailable:
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetEffect(seam.EffectNone)
	}
}
