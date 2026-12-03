package palace

// similarity_derived_edges.go — Gormlin-native. The similarity projection's
// neighbor lists as typed DERIVED edges for graph context, graph expand, graph
// query and recall's graph stages (Jeff 2026-12-01 11:39 PT: "no edges means
// no graph"). Nothing here is stored: an edge is relation "similar", class
// EdgeClassSimilarity, strength = cosine, provenance "derived", read from the
// in-memory state made current at the caller's own View (incrementally when it
// is behind). "similar" is not a registered relation, so no caller can author
// a stored row that collides with it; the walk admits it by its derived class.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RelationSimilar is the derived similarity edge's relation name.
const RelationSimilar = "similar"

// ProvenanceSourceDerived marks a claim computed by a projection rather than
// authored. It is not accepted by SemanticEdge.Validate, which governs writes.
const ProvenanceSourceDerived ProvenanceSource = "derived"

const similarityDerivedActor = "palace.similarity.projection"

// Derived-state availability, reported on every traversal that asked for it.
const (
	similarityDerivedReady    = "ready"
	similarityDerivedUnwired  = "similarity_unwired"
	similarityDerivedFileOnly = "file_backed_state"
	// similarityDerivedBuilding: the state is being built off the caller's
	// path; build carries the typed progress (similarity_async.go).
	similarityDerivedBuilding = seam.PalaceSimilarityDegradationBuilding
)

type similarityReverseRecord struct {
	source int64
	record SimilarityRecord
}

// similarityDerived is one call's immutable view of the derived edges.
type similarityDerived struct {
	lists   map[int64][]SimilarityRecord
	reverse map[int64][]similarityReverseRecord
	policy  SimilarityPolicy
	builtAt time.Time
	state   string
	cohort  VectorCohort
	build   *seam.PalaceSimilarityDegradation
}

// similarityDerivedFor resolves the derived edges current at view. It never
// fails the caller: an unavailable state comes back empty with its cause.
func similarityDerivedFor(ctx context.Context, source ProjectionSource, view View) *similarityDerived {
	store, _ := source.(*Store)
	p := store.similarityProjectionFor()
	if p == nil || view == nil {
		return &similarityDerived{state: similarityDerivedUnwired}
	}
	return p.derivedAt(ctx, view)
}

func (p *SimilarityProjection) derivedAt(ctx context.Context, view View) *similarityDerived {
	database, digest := view.Database(), view.Generation().Digest
	for attempt := 0; attempt < 4; attempt++ {
		policy, _, err := p.resolvePolicy(ctx)
		if err != nil {
			return &similarityDerived{state: similarityErrorCause(err)}
		}
		cohort, err := p.resolveCohort(ctx)
		if err != nil {
			return &similarityDerived{state: similarityErrorCause(err)}
		}
		p.mu.Lock()
		b := p.built[database]
		job := p.jobs[database]
		matches := b != nil && b.policy == policy && b.builtUnder.Cohort == cohort && b.generation.Digest == digest
		if matches && b.corpus != nil {
			out := &similarityDerived{lists: b.neighbors, policy: b.policy, builtAt: b.builtAt, state: similarityDerivedReady, cohort: cohort}
			p.mu.Unlock()
			return out
		}
		p.mu.Unlock()
		if matches {
			return &similarityDerived{state: similarityDerivedFileOnly}
		}
		if job != nil {
			// A full build is running: wait briefly, never for the whole build.
			if job.wait(ctx, similarityReadWait) {
				if job.err != nil && !errors.Is(job.err, context.Canceled) && !similarityIsStale(job.err) {
					return &similarityDerived{state: similarityErrorCause(job.err)}
				}
				continue
			}
			return &similarityDerived{state: similarityDerivedBuilding, build: p.degradedRead(job, "graph", "none")}
		}
		if failed := p.retainedFailure(ctx, database); failed != nil { // inside its backoff: no catch-up walk, as the neighbors read
			return &similarityDerived{state: failed.cause, build: p.failedRead(failed, "graph", "none")}
		}
		err = p.rebuildHeld(ctx, view, true)
		if cause, ok := similarityNeedsBuild(err); ok {
			job, failed := p.startOrJoin(ctx, database, cause)
			if failed != nil { // the last build failed and its retry is not due: its typed cause, at once
				return &similarityDerived{state: failed.cause, build: p.failedRead(failed, "graph", "none")}
			}
			if job == nil {
				return &similarityDerived{state: CauseProjectionUnavailable}
			}
			continue
		}
		if err != nil {
			return &similarityDerived{state: similarityErrorCause(err)}
		}
	}
	return &similarityDerived{state: CauseProjectionStale}
}

func similarityErrorCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "context_cancelled"
	}
	return "similarity_unavailable"
}

// out is id's own list, honoring RequireReciprocal.
func (d *similarityDerived) out(id int64) []SimilarityRecord {
	if d == nil {
		return nil
	}
	records := d.lists[id]
	if !d.policy.RequireReciprocal {
		return records
	}
	kept := make([]SimilarityRecord, 0, len(records))
	for _, record := range records {
		if record.Reciprocal {
			kept = append(kept, record)
		}
	}
	return kept
}

// in is every list that names id, built once per call.
func (d *similarityDerived) in(id int64) []similarityReverseRecord {
	if d == nil || len(d.lists) == 0 {
		return nil
	}
	if d.reverse == nil {
		d.reverse = make(map[int64][]similarityReverseRecord)
		for source := range d.lists {
			for _, record := range d.out(source) {
				d.reverse[record.Target] = append(d.reverse[record.Target], similarityReverseRecord{source: source, record: record})
			}
		}
	}
	return d.reverse[id]
}

// edge renders one derived neighbor as an Edge row shape (never stored).
func (d *similarityDerived) edge(source int64, record SimilarityRecord) Edge {
	return Edge{SourceID: source, TargetID: record.Target, RelationType: RelationSimilar, Class: EdgeClassSimilarity,
		Strength: record.Score, CreatedAt: d.builtAt, CreatedBy: similarityDerivedActor}
}

// claims lifts every derived edge into the typed walk vocabulary.
func (d *similarityDerived) claims(database string) []ClassedSemanticEdge {
	if d == nil || len(d.lists) == 0 {
		return nil
	}
	var out []ClassedSemanticEdge
	for source := range d.lists {
		for _, record := range d.out(source) {
			if claim, ok := similarityDerivedClaim(database, source, record, d.builtAt); ok {
				out = append(out, claim)
			}
		}
	}
	return out
}

func similarityDerivedClaim(database string, source int64, record SimilarityRecord, builtAt time.Time) (ClassedSemanticEdge, bool) {
	from, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(source, 10))
	if err != nil {
		return ClassedSemanticEdge{}, false
	}
	to, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(record.Target, 10))
	if err != nil {
		return ClassedSemanticEdge{}, false
	}
	if builtAt.IsZero() {
		builtAt = time.Unix(0, 0).UTC()
	}
	confidence := math.Max(0, math.Min(1, record.Score))
	return ClassedSemanticEdge{Class: EdgeClassSimilarity, SemanticEdge: SemanticEdge{From: from, To: to, RelationType: RelationSimilar,
		Provenance: Provenance{Source: ProvenanceSourceDerived, Actor: similarityDerivedActor, CreatedAt: builtAt},
		Confidence: confidence, ValidFrom: builtAt,
		Evidence: []string{fmt.Sprintf("cosine:%.4f", record.Score), "band:" + similarityBand(record.Score), "rank:" + strconv.Itoa(record.Rank)}}}, true
}
