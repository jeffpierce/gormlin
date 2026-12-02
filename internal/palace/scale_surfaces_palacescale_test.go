//go:build palacescale

package palace_test

// scale_surfaces: the Palace surfaces cmd/gormlin composes beside recall
// (window_normal_palace.go composeWindowPalace, headless.go openHeadlessPalace),
// built the same way over the session's Store and in the same order:
//
//   - crosslink query and graph context (palace_crosslink.go
//     composePalaceSurfaces): NewCrosslinkService(store, store),
//     NewGraphContextService(store);
//   - maintenance over recall's own AuthorityProjection and an IndexCoverage
//     pinned from the Store's persisted profile (palace_maintenance.go
//     composePalaceMaintenance, SetCoveragePin = maintenanceCoveragePin);
//   - the similarity projection with that coverage projection, its service and
//     the coverage decorator (palace_similarity.go composePalaceSimilarity,
//     palace_similarity_coverage.go, condensed below);
//   - backup is the Store itself (palace_backup.go); citations read the Store
//     as a ProjectionSource (palace_citations.go).
//
// NewSimilarityProjection registers on the Store, so every session carries the
// write hook the app carries on every save, edit, embed and link
// (similarity_write_hook.go), and graph query/context/expand read its derived
// edges (similarity_derived_edges.go). There is no configuration authority:
// the embedding pin is the harness model at revision 1 and the similarity
// policy is DefaultSimilarityPolicy at revision 1, what the app's defaults read.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const scaleConfigRevision = 1

type scaleSurfaces struct {
	store       *palace.Store
	log         *slog.Logger
	crosslink   seam.PalaceCrosslinkQueryService
	graph       *palace.GraphContextService
	coverage    *palace.IndexCoverage
	maintenance *palace.MaintenanceService
	similarity  *palace.SimilarityProjection
	neighbors   *palace.SimilarityService
	citations   seam.PalaceCitationsService
}

func composeScaleSurfaces(store *palace.Store, authority *palace.AuthorityProjection, log *slog.Logger) *scaleSurfaces {
	s := &scaleSurfaces{store: store, log: log}
	s.crosslink = palace.NewCrosslinkService(store, store, log)
	s.graph = palace.NewGraphContextService(store, log)
	s.coverage = palace.NewIndexCoverage(log)
	cohort, _ := palace.PinnedCohortFromStore(store, scaleModel)
	s.coverage.SetPinnedCohort(cohort, scaleConfigRevision)
	s.maintenance = palace.NewMaintenanceService(store, authority, s.coverage, log)
	s.maintenance.SetCoveragePin(s.coveragePin)
	s.similarity = palace.NewSimilarityProjection(store, scaleSimilarityPolicy, s.similarityCohort, log)
	s.similarity.SetCoverageProjection(s.coverage)
	s.neighbors = palace.NewSimilarityService(store, s.similarity)
	s.citations = palace.NewCitationsService(store, log)
	return s
}

// coveragePin is indexCoverageReader.maintenanceCoveragePin and
// resolveCoveragePin: the persisted pin for the configured model, published on
// the coverage projection, per read and network-free.
func (s *scaleSurfaces) coveragePin(context.Context) (palace.VectorCohort, uint64, error) {
	cohort, _ := palace.PinnedCohortFromStore(s.store, scaleModel)
	s.coverage.SetPinnedCohort(cohort, scaleConfigRevision)
	return cohort, scaleConfigRevision, nil
}

func scaleSimilarityPolicy(context.Context) (palace.SimilarityPolicy, uint64, error) {
	return palace.DefaultSimilarityPolicy(), scaleConfigRevision, nil
}

// similarityCohort is similarityCohortReader: the pinned cohort, refused when
// the Store has persisted no complete profile for the model.
func (s *scaleSurfaces) similarityCohort(context.Context) (palace.VectorCohort, error) {
	cohort, source := palace.PinnedCohortFromStore(s.store, scaleModel)
	if !palace.PinnedCohortComplete(cohort) {
		return palace.VectorCohort{}, fmt.Errorf("scale similarity cohort is incomplete (pinned cohort source %s)", source)
	}
	return cohort, nil
}

// similarityNeighbors is similarityCoverageReader.SimilarityNeighbors,
// condensed: one observed unit; an inner read whose coverage stamp names its
// own generation returns; a stamped read without one retries as current (the
// path every first read of a session takes: nothing is built, the stamped read
// answers empty); a current read without one pairs a pinned coverage read.
func (s *scaleSurfaces) similarityNeighbors(ctx context.Context, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	return palace.ObserveSimilarityNeighbors(ctx, s.log, in, func(ctx context.Context) (seam.PalaceSimilarityNeighborsReply, error) {
		request := in
		for {
			reply, err := s.neighbors.SimilarityNeighbors(ctx, request)
			if err != nil {
				return reply, err
			}
			if stamp := reply.CoverageStamp; stamp != nil && stamp.Generation.Digest == reply.Generation.Digest {
				return reply, nil
			}
			if request.Freshness != seam.PalaceSimilarityFreshnessCurrent {
				request.Freshness = seam.PalaceSimilarityFreshnessCurrent
				continue
			}
			cohort, revision, _ := s.coveragePin(ctx)
			_, err = s.coverage.ReadPinned(ctx, s.store, seam.PalaceIndexCoverageQuery{Database: in.Database, Freshness: "current"}, cohort, revision)
			return reply, err
		}
	})
}

// similarityCurrent waits until the similarity state of database is built at
// the Store's current Generation: the write hook's catch-up has landed. It
// reports false on timeout or when nothing was ever built.
func (s *scaleSurfaces) similarityCurrent(database string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		built, state, _ := s.similarity.Stamp(database)
		if state == palace.ProjectionEmpty {
			return false
		}
		current, err := s.store.CurrentGeneration(context.Background(), database)
		if err == nil && state == palace.ProjectionReady && built.Digest == current.Digest {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}
