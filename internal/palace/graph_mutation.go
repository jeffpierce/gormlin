package palace

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const graphCommandIDLimit = 128

func (s *Store) MutateGraph(ctx context.Context, in seam.PalaceGraphMutation) (seam.PalaceGraphReceipt, error) {
	if s == nil {
		return seam.PalaceGraphReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace graph service is unavailable.", "store_unavailable")
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphReceipt{}, err
	}
	if err := validateGraphMutation(in); err != nil {
		return seam.PalaceGraphReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The Palace graph mutation is invalid.", err.Error())
	}
	writer := s.writerStamp(ctx, "MutateGraph")
	hold := s.lockFor("graph_"+string(in.Action), in.Database)
	defer hold.unlock()
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphReceipt{}, err
	}
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		s.graphMutationDiagnostic(in, 0, 0, 0, "unavailable", err.Error())
		return seam.PalaceGraphReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if in.Action == "link" && (engine.Memories[in.SourceID] == nil || engine.Memories[in.SourceID].ID != in.SourceID || engine.Memories[in.TargetID] == nil || engine.Memories[in.TargetID].ID != in.TargetID) {
		s.graphMutationDiagnostic(in, engine.GraphRevision, 0, 0, "rejected", "memory_missing")
		return seam.PalaceGraphReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever, "The source or target memory no longer exists.", "memory_missing")
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphReceipt{}, err
	}
	var keys map[graphMutationPair]struct{}
	var plannedRemoved int64
	if in.Action == "unlink" {
		keys = graphMutationPairs(in)
		plannedRemoved = countGraphMutationRows(engine.OutEdges, keys)
		if plannedRemoved == 0 {
			s.graphMutationDiagnostic(in, engine.GraphRevision, 0, 0, "rejected", "graph_edge_missing")
			return seam.PalaceGraphReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "No matching semantic relationship was found.", "graph_edge_missing")
		}
	}
	var presence graphLinkPresence
	if in.Action == "link" {
		presence = findGraphLinkPresence(engine, in)
		if presence.complete(in) {
			return s.graphAlreadyPresentReceipt(in, engine.GraphRevision, presence, writer), nil
		}
	}
	nextRevision, err := nextGraphRevision(engine)
	if err != nil {
		return seam.PalaceGraphReceipt{}, err
	}
	candidate := cloneSnapshot(engine)
	added, removed := int64(0), int64(0)
	if in.Action == "link" {
		now := time.Now().UTC()
		edge := &Edge{SourceID: in.SourceID, TargetID: in.TargetID, RelationType: in.RelationType, Class: EdgeClassSemantic, Strength: *in.Strength, Bidirectional: in.Bidirectional, CreatedAt: now, CreatedBy: "palace.graph.mutate", AuthoredBy: stampPtr(writer)}
		// Only the directions not already stored are written (never a second identical row).
		if !presence.forward {
			candidate.OutEdges[in.SourceID] = append(candidate.OutEdges[in.SourceID], edge)
			candidate.InEdges[in.TargetID] = append(candidate.InEdges[in.TargetID], edge)
			added++
		}
		if in.Bidirectional && in.SourceID != in.TargetID && !presence.reverse {
			reverse := *edge
			reverse.SourceID, reverse.TargetID = in.TargetID, in.SourceID
			candidate.OutEdges[reverse.SourceID] = append(candidate.OutEdges[reverse.SourceID], &reverse)
			candidate.InEdges[reverse.TargetID] = append(candidate.InEdges[reverse.TargetID], &reverse)
			added++
		}
	} else {
		removed = plannedRemoved
		removeGraphMutationRows(candidate.OutEdges, keys)
		removeGraphMutationRows(candidate.InEdges, keys)
	}
	candidate.GraphRevision = nextRevision
	now := time.Now().UTC().Format(time.RFC3339Nano)
	receipt := graphMutationReceipt{CommandID: in.CommandID, Database: in.Database, Action: string(in.Action), SourceID: in.SourceID, TargetID: in.TargetID, RelationType: in.RelationType, Bidirectional: in.Bidirectional, Added: added, Removed: removed, GraphRevision: nextRevision, SavedAt: now, Writer: stampPtr(writer)}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceGraphReceipt{}, err
	}
	s.engines[in.Database] = candidate
	if err := s.checkpointLocked(in.Database, "graph"); err != nil {
		delete(s.engines, in.Database)
		s.graphMutationDiagnostic(in, nextRevision, added, removed, "failed", err.Error())
		return seam.PalaceGraphReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff, "The graph change could not be persisted.", "snapshot_save_failed")
	}
	s.graphMutationDiagnostic(in, nextRevision, added, removed, "applied", "snapshot_persisted")
	s.writerDecision("graph_"+string(in.Action), in.Database, in.CommandID, writer)
	return s.graphReceiptWire(receipt), nil
}

func validateGraphMutation(in seam.PalaceGraphMutation) error {
	if in.CommandID == "" || strings.TrimSpace(in.CommandID) == "" || len([]byte(in.CommandID)) > graphCommandIDLimit || !utf8.ValidString(in.CommandID) || in.Database == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || !utf8.ValidString(in.Database) || in.SourceID < 1 || in.TargetID < 1 {
		return errors.New("command, database or endpoint is invalid")
	}
	if in.Action != "link" && in.Action != "unlink" {
		return errors.New("graph action is unsupported")
	}
	if in.RelationType == "" || strings.TrimSpace(in.RelationType) == "" || len([]byte(in.RelationType)) > maxGraphRelation || !utf8.ValidString(in.RelationType) {
		return errors.New("relation type is invalid")
	}
	if in.Action == "link" {
		if in.Strength == nil || math.IsNaN(*in.Strength) || math.IsInf(*in.Strength, 0) || *in.Strength < 0 {
			return errors.New("link strength is invalid")
		}
	} else if in.Strength != nil {
		return errors.New("unlink must omit strength")
	}
	return nil
}

func nextGraphRevision(engine *snapshotData) (uint64, error) {
	if engine.GraphRevision == ^uint64(0) {
		return 0, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryNever, "The graph revision cannot advance safely.", "graph_revision_overflow")
	}
	return engine.GraphRevision + 1, nil
}

type graphMutationPair struct {
	source, target int64
	relation       string
}

func graphMutationPairs(in seam.PalaceGraphMutation) map[graphMutationPair]struct{} {
	keys := map[graphMutationPair]struct{}{{source: in.SourceID, target: in.TargetID, relation: in.RelationType}: {}}
	if in.Bidirectional && in.SourceID != in.TargetID {
		keys[graphMutationPair{source: in.TargetID, target: in.SourceID, relation: in.RelationType}] = struct{}{}
	}
	return keys
}

func countGraphMutationRows(index map[int64][]*Edge, keys map[graphMutationPair]struct{}) int64 {
	var count int64
	for _, edges := range index {
		for _, edge := range edges {
			if edge != nil {
				if _, ok := keys[graphMutationPair{source: edge.SourceID, target: edge.TargetID, relation: edge.RelationType}]; ok && edge.Class == EdgeClassSemantic {
					count++
				}
			}
		}
	}
	return count
}

func countIncidentGraphRows(index map[int64][]*Edge, id int64) int64 {
	var count int64
	for _, edges := range index {
		for _, edge := range edges {
			if edge != nil && (edge.SourceID == id || edge.TargetID == id) {
				count++
			}
		}
	}
	return count
}

func countIncidentGraphRowsBoth(engine *snapshotData, id int64) int64 {
	return countIncidentGraphRows(engine.OutEdges, id) + countIncidentGraphRows(engine.InEdges, id)
}

func removeGraphMutationRows(index map[int64][]*Edge, keys map[graphMutationPair]struct{}) {
	for bucket, edges := range index {
		kept := make([]*Edge, 0, len(edges))
		for _, edge := range edges {
			if edge != nil {
				if _, ok := keys[graphMutationPair{source: edge.SourceID, target: edge.TargetID, relation: edge.RelationType}]; ok && edge.Class == EdgeClassSemantic {
					continue
				}
			}
			kept = append(kept, edge)
		}
		index[bucket] = kept
	}
}

func (s *Store) graphReceiptWire(in graphMutationReceipt) seam.PalaceGraphReceipt {
	return seam.PalaceGraphReceipt{CommandID: in.CommandID, Database: in.Database, Action: seam.PalaceGraphAction(in.Action), SourceID: in.SourceID, TargetID: in.TargetID, RelationType: in.RelationType, Bidirectional: in.Bidirectional, Added: int(in.Added), Removed: int(in.Removed), GraphRevision: in.GraphRevision, SavedAt: in.SavedAt, WrittenBy: s.writtenBy(in.Writer)}
}

func (s *Store) graphMutationDiagnostic(in seam.PalaceGraphMutation, result uint64, added, removed int64, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "graph_mutation", "command_id", in.CommandID, "database", in.Database, "action", in.Action, "source_id", in.SourceID, "target_id", in.TargetID, "result_revision", result, "added", added, "removed", removed, "outcome", outcome, "cause", cause}
	logOutcome(s.log, outcome, "palace graph mutation", args...)
}

var _ seam.PalaceGraphMutationService = (*Store)(nil)
