package palace

// similarity_service_unit.go — the one terminal event of each similarity
// read. The outermost owner of the read (the service method, or a decorator
// through ObserveSimilarityNeighbors) ends the unit by defer after the final
// reply is built or the refusal decided, so the event says what the caller got.
// A read changes nothing durable: a served read is effect observed, a refusal
// effect none.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SimilarityNeighbors implements seam.PalaceSimilarityService. Called on its
// own it owns the read's one unit. Called inside ObserveSimilarityNeighbors,
// for a decorator that may read more than once and may still refuse what this
// service served, it only records into the observer's unit, and the observer
// ends that unit from the result the operator actually gets.
func (s *SimilarityService) SimilarityNeighbors(ctx context.Context, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	if unit, ok := ctx.Value(similarityNeighborsUnitKey{}).(*diag.Unit); ok {
		unit.Count("service_reads", 1)
		return s.neighborsExplore(ctx, unit, in)
	}
	return ObserveSimilarityNeighbors(ctx, s.unitLog(), in, func(ctx context.Context) (seam.PalaceSimilarityNeighborsReply, error) {
		return s.SimilarityNeighbors(ctx, in)
	})
}

type similarityNeighborsUnitKey struct{}

// ObserveSimilarityNeighbors runs read as one operator-facing neighbors read
// and writes its one palace.similarity.neighbors event after read returns, so
// the event names the final reply or refusal however many service reads read
// made. in is the request as the operator sent it. A decorator around a
// SimilarityService wraps its whole method body in this.
func ObserveSimilarityNeighbors(ctx context.Context, log *slog.Logger, in seam.PalaceSimilarityNeighborsRequest,
	read func(context.Context) (seam.PalaceSimilarityNeighborsReply, error)) (reply seam.PalaceSimilarityNeighborsReply, err error) {
	ctx, unit := diag.StartUnit(ctx, log, diag.UnitSpec{Kind: "palace.similarity.neighbors", Module: seam.ModulePalaceSimilarity})
	defer unit.End(&err)
	unit.Set("database", in.Database)
	unit.Set("memory_id", in.MemoryID)
	unit.Set("freshness", string(similarityNormalizeFreshness(in.Freshness)))
	unit.Set("limit", in.Limit)
	reply, err = read(context.WithValue(ctx, similarityNeighborsUnitKey{}, unit))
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
