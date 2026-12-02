package palace

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxGraphRelation = 256
	maxGraphSubject  = 1024
)

// QueryGraph is a read-only projection of the native edge indexes.  The
// snapshot remains behind the Palace lock for the whole stored page, so no
// endpoint or relationship can be assembled from different generations. The
// derived similar edges are added after the lock is released
// (graph_query_derived.go), apart from the paged stored Edges.
func (s *Store) QueryGraph(ctx context.Context, in seam.PalaceGraphQuery) (seam.PalaceGraphPage, error) {
	page, err := s.queryGraphStored(ctx, in)
	if err != nil {
		return page, err
	}
	s.addDerivedGraphEdges(ctx, &page, in.MemoryID)
	return page, nil
}

func (s *Store) queryGraphStored(ctx context.Context, in seam.PalaceGraphQuery) (seam.PalaceGraphPage, error) {
	started := time.Now()
	if s == nil {
		return seam.PalaceGraphPage{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace graph service is unavailable.", "store_unavailable")
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphPage{}, err
	}
	if !validName(in.Database) || !utf8.ValidString(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || in.MemoryID < 1 || in.Offset < 0 || in.Limit < 0 {
		return seam.PalaceGraphPage{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The Palace graph query is invalid.", "invalid_query")
	}
	direction := in.Direction
	if direction == "" {
		direction = "both"
	}
	if direction != "outgoing" && direction != "incoming" && direction != "both" {
		return seam.PalaceGraphPage{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The Palace graph direction is invalid.", "invalid_direction")
	}
	intent, activeOnly, err := graphReadIntent(in.Intent)
	if err != nil {
		return seam.PalaceGraphPage{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = 25
	}
	if limit > 100 {
		return seam.PalaceGraphPage{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The Palace graph query limit is too large.", "query_limit_bound")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphPage{}, err
	}
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		s.graphDiagnostic(in, string(direction), 0, "unavailable", err.Error(), time.Since(started))
		return seam.PalaceGraphPage{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	root := engine.Memories[in.MemoryID]
	if root == nil || root.ID != in.MemoryID {
		s.graphDiagnostic(in, string(direction), 0, "missing", "memory_missing", time.Since(started))
		return seam.PalaceGraphPage{}, memoryNotFoundWithCause(in.Database, in.MemoryID, "memory_missing")
	}
	if err := validGraphMemory(*root); err != nil {
		s.graphDiagnostic(in, string(direction), 0, "malformed", "root_memory_invalid", time.Since(started))
		return seam.PalaceGraphPage{}, graphError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The named Palace snapshot contains an invalid memory.", "snapshot_malformed")
	}

	edges, err := collectGraphEdges(ctx, engine, in.MemoryID, string(direction))
	if err != nil {
		if ctxErr := contextErr(ctx); ctxErr != nil {
			return seam.PalaceGraphPage{}, ctxErr
		}
		s.graphDiagnostic(in, string(direction), 0, "malformed", err.Error(), time.Since(started))
		return seam.PalaceGraphPage{}, graphError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The named Palace snapshot contains an invalid relationship.", "snapshot_malformed")
	}
	edges, skippedArchived := graphQueryActiveEdges(engine, in.MemoryID, edges, activeOnly)
	sort.SliceStable(edges, func(i, j int) bool { return graphEdgeLess(edges[i], edges[j]) })
	total := len(edges)
	start := in.Offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	out := make([]seam.PalaceGraphEdge, 0, end-start)
	for _, edge := range edges[start:end] {
		wire, err := s.graphEdgeWire(engine, edge)
		if err != nil {
			s.graphDiagnostic(in, string(direction), total, "malformed", err.Error(), time.Since(started))
			return seam.PalaceGraphPage{}, graphError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The named Palace snapshot contains an invalid relationship endpoint.", "snapshot_malformed")
		}
		out = append(out, wire)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s.graphDiagnostic(in, string(direction), total, "success", "", time.Since(started))
	return seam.PalaceGraphPage{Database: in.Database, Memory: s.graphMemoryWire(*root), GraphRevision: engine.GraphRevision, Direction: direction,
		Edges: out, Total: total, Offset: in.Offset, Limit: limit, ObservedAt: now, Intent: intent, SkippedArchived: skippedArchived}, nil
}

func collectGraphEdges(ctx context.Context, engine *snapshotData, root int64, direction string) ([]*Edge, error) {
	out := make([]*Edge, 0)
	if direction == "outgoing" || direction == "both" {
		for _, edge := range engine.OutEdges[root] {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
			if err := validGraphEdge(edge); err != nil {
				return nil, err
			}
			if edge.SourceID != root {
				return nil, errors.New("outgoing edge is in the wrong index")
			}
			out = append(out, edge)
		}
	}
	if direction != "incoming" && direction != "both" {
		return out, nil
	}
	outgoing := out
	usedSelf := make([]bool, len(outgoing))
	for _, edge := range engine.InEdges[root] {
		if err := contextErr(ctx); err != nil {
			return nil, err
		}
		if err := validGraphEdge(edge); err != nil {
			return nil, err
		}
		if edge.TargetID != root {
			return nil, errors.New("incoming edge is in the wrong index")
		}
		if direction == "both" && edge.SourceID == edge.TargetID {
			for i, stored := range outgoing {
				if !usedSelf[i] && stored.SourceID == stored.TargetID && graphStoredEdgeEqual(stored, edge) {
					usedSelf[i] = true
					edge = nil
					break
				}
			}
			if edge == nil {
				continue
			}
		}
		out = append(out, edge)
	}
	return out, nil
}

func graphStoredEdgeEqual(left, right *Edge) bool {
	return left.SourceID == right.SourceID && left.TargetID == right.TargetID && left.RelationType == right.RelationType && left.Class == right.Class && left.Strength == right.Strength && left.CreatedAt.Equal(right.CreatedAt) && left.CreatedBy == right.CreatedBy && left.Bidirectional == right.Bidirectional && reflect.DeepEqual(left.Metadata, right.Metadata)
}

func graphEdgeLess(a, b *Edge) bool {
	if a.SourceID != b.SourceID {
		return a.SourceID < b.SourceID
	}
	if a.TargetID != b.TargetID {
		return a.TargetID < b.TargetID
	}
	if a.RelationType != b.RelationType {
		return a.RelationType < b.RelationType
	}
	if a.Class != b.Class {
		return a.Class < b.Class
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.Strength < b.Strength
}

func validGraphEdge(edge *Edge) error {
	if edge == nil || edge.SourceID < 1 || edge.TargetID < 1 || !utf8.ValidString(edge.RelationType) || len([]byte(edge.RelationType)) > maxGraphRelation || math.IsNaN(edge.Strength) || math.IsInf(edge.Strength, 0) {
		return errors.New("invalid graph edge")
	}
	return nil
}

func validGraphMemory(memory Memory) error {
	if !utf8.ValidString(memory.Subject) || len([]byte(memory.Subject)) > maxGraphSubject {
		return errors.New("invalid graph memory subject")
	}
	return nil
}

func (s *Store) graphMemoryWire(memory Memory) seam.PalaceGraphMemory {
	return seam.PalaceGraphMemory{ID: memory.ID, Subject: memory.Subject, UpdatedAt: memory.UpdatedAt.UTC().Format(time.RFC3339Nano), Archived: memory.IsArchived, WrittenBy: s.writtenBy(memoryWriter(memory))}
}

func (s *Store) graphEdgeWire(engine *snapshotData, edge *Edge) (seam.PalaceGraphEdge, error) {
	source, sourceOK := engine.Memories[edge.SourceID]
	target, targetOK := engine.Memories[edge.TargetID]
	if sourceOK && source != nil && source.ID != edge.SourceID {
		return seam.PalaceGraphEdge{}, errors.New("source identity mismatch")
	}
	if targetOK && target != nil && target.ID != edge.TargetID {
		return seam.PalaceGraphEdge{}, errors.New("target identity mismatch")
	}
	if sourceOK && source != nil {
		if err := validGraphMemory(*source); err != nil {
			return seam.PalaceGraphEdge{}, err
		}
	}
	if targetOK && target != nil {
		if err := validGraphMemory(*target); err != nil {
			return seam.PalaceGraphEdge{}, err
		}
	}
	sourceWire := seam.PalaceGraphMemory{ID: edge.SourceID, Missing: !sourceOK || source == nil}
	targetWire := seam.PalaceGraphMemory{ID: edge.TargetID, Missing: !targetOK || target == nil}
	if source != nil {
		sourceWire = s.graphMemoryWire(*source)
	}
	if target != nil {
		targetWire = s.graphMemoryWire(*target)
	}
	return seam.PalaceGraphEdge{Source: sourceWire, Target: targetWire, RelationType: edge.RelationType, Class: graphClassName(edge.Class), ClassValue: int(edge.Class), Strength: edge.Strength, CreatedAt: edge.CreatedAt.UTC().Format(time.RFC3339Nano), Bidirectional: edge.Bidirectional, AuthoredBy: s.writtenBy(edge.AuthoredBy)}, nil
}

// graphClassName names a stored class from the one declared table in types.go
// An unregistered value is reported as "class_<n>" with its stored number, never silently
// presented as one of the five.
func graphClassName(class EdgeClass) string {
	switch class {
	case EdgeClassUnclassified:
		return "unclassified"
	case EdgeClassSemantic:
		return "semantic"
	case EdgeClassCitation:
		return "citation"
	case EdgeClassSimilarity:
		return "similarity"
	case EdgeClassSuggestion:
		return "suggestion"
	default:
		return fmt.Sprintf("class_%d", int(class))
	}
}

// graphError is the one typed error every graph, crosslink and graph-context
// refusal is built from — crosslink_query.go's crosslinkRefused and
// graph_context_wire.go's graphExpandRefused both call it, which is why filling
// CauseType here covers all three stages.
//
// CauseType and UnderlyingCause.Type are DISTINCT fields
// (internal/seam/errors.go:139-147): the second is this stage's own token and is
// what the diagnostics log, the first is the closed wire classification
// the wire contract asks the producer to supply. No boundary composes it. graph_error_cause.go holds the table.
func graphError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, CauseType: graphRefusalCause(code, phase, cause), UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func (s *Store) graphDiagnostic(in seam.PalaceGraphQuery, direction string, total int, outcome, cause string, duration time.Duration) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "graph_query", "database", in.Database, "memory_id", in.MemoryID, "direction", direction, "offset", in.Offset, "limit", in.Limit, "total", total, "observed_at", time.Now().UTC().Format(time.RFC3339Nano), "duration_ms", duration.Milliseconds(), "outcome", outcome, "cause", cause}
	logOutcome(s.log, outcome, "palace graph query", args...)
}

var _ seam.PalaceGraphService = (*Store)(nil)
