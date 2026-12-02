package palace

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// graphLinkPresence reports which directions of a requested semantic link
// already exist, keyed on (source, target, relation_type, class semantic). A
// link whose every requested direction exists is a no-op, never a second row.
type graphLinkPresence struct {
	forward, reverse bool
	existingStrength float64
	existingCreated  string
}

func findGraphLinkPresence(engine *snapshotData, in seam.PalaceGraphMutation) graphLinkPresence {
	var p graphLinkPresence
	for _, edge := range engine.OutEdges[in.SourceID] {
		if edge != nil && edge.Class == EdgeClassSemantic && edge.RelationType == in.RelationType && edge.SourceID == in.SourceID && edge.TargetID == in.TargetID {
			if !p.forward {
				p.existingStrength, p.existingCreated = edge.Strength, edge.CreatedAt.UTC().Format(time.RFC3339Nano)
			}
			p.forward = true
		}
	}
	if in.Bidirectional && in.SourceID != in.TargetID {
		for _, edge := range engine.OutEdges[in.TargetID] {
			if edge != nil && edge.Class == EdgeClassSemantic && edge.RelationType == in.RelationType && edge.SourceID == in.TargetID && edge.TargetID == in.SourceID {
				p.reverse = true
			}
		}
	}
	return p
}

// complete is true when nothing needs to be written for this request.
func (p graphLinkPresence) complete(in seam.PalaceGraphMutation) bool {
	return p.forward && (!in.Bidirectional || in.SourceID == in.TargetID || p.reverse)
}

// graphAlreadyPresentReceipt answers a repeat link: no row, no revision bump,
// no snapshot write, and the reply says so.
func (s *Store) graphAlreadyPresentReceipt(in seam.PalaceGraphMutation, revision uint64, p graphLinkPresence, writer seam.WriterStamp) seam.PalaceGraphReceipt {
	if s.log != nil {
		s.log.Info("palace graph mutation", "module", "palace", "operation", "graph_mutation", "command_id", in.CommandID, "database", in.Database, "action", in.Action, "source_id", in.SourceID, "target_id", in.TargetID, "relation_type", in.RelationType, "result_revision", revision, "added", 0, "removed", 0, "outcome", "already_present", "cause", "graph_edge_already_present", "existing_created_at", p.existingCreated, "existing_strength", p.existingStrength, "requested_strength", *in.Strength)
	}
	receipt := s.graphReceiptWire(graphMutationReceipt{CommandID: in.CommandID, Database: in.Database, Action: string(in.Action), SourceID: in.SourceID, TargetID: in.TargetID, RelationType: in.RelationType, Bidirectional: in.Bidirectional, GraphRevision: revision, SavedAt: time.Now().UTC().Format(time.RFC3339Nano), Writer: stampPtr(writer)})
	receipt.AlreadyPresent = true
	return receipt
}
