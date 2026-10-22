package palace

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// legacyGraphEdge is the quarry's persisted shape. Its EdgeClass was uint8;
// the clean-room type is intentionally still int, so gob cannot decode that
// field directly because gob rejects signed/unsigned changes.
type legacyGraphEdge struct {
	SourceID      int64
	TargetID      int64
	RelationType  string
	Class         uint8
	Strength      float64
	CreatedAt     time.Time
	CreatedBy     string
	Bidirectional bool
	Metadata      map[string]interface{}
	// AuthoredBy is absent from a quarry snapshot (nil). It is mirrored here so
	// a snapshot that carries it and also trips the class-width compatibility
	// decode keeps it, since gob drops fields the decode target lacks. The
	// CreatedBy tag above stays the classification tag, intact.
	AuthoredBy *seam.WriterStamp
}

type legacySnapshotData struct {
	Name                 string
	Memories             map[int64]*Memory
	NextID               int64
	GraphRevision        uint64
	PersistenceLineageID string
	AppliedWALSequence   uint64
	OutEdges             map[int64][]*legacyGraphEdge
	InEdges              map[int64][]*legacyGraphEdge
	BrowserImports       map[string]browserAnswerImport
	InstructionSnapshots map[string]instructionSnapshot
	MemoryReceipts       map[string]memoryMutationReceipt
	EmbeddingReceipts    map[string]semanticEmbeddingReceipt
	IndexRuns            map[string]indexRun
	IndexReceipts        map[string]indexCommandReceipt
	GraphReceipts        map[string]graphMutationReceipt
	MaintenanceReceipts  map[string]maintenanceReceipt
	AutoEmbeds           map[int64]autoEmbedJob
}

func decodeSnapshotBytes(raw []byte) (*snapshotData, error) {
	var current snapshotData
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&current); err == nil {
		ensureSnapshotMaps(&current)
		return &current, nil
	} else if !isLegacyClassDecodeError(err) {
		return nil, err
	} else {
		var legacy legacySnapshotData
		if legacyErr := gob.NewDecoder(bytes.NewReader(raw)).Decode(&legacy); legacyErr != nil {
			return nil, fmt.Errorf("native snapshot decode failed: %v; unsigned-class compatibility decode failed: %w", err, legacyErr)
		}
		converted := convertLegacySnapshot(&legacy)
		ensureSnapshotMaps(converted)
		return converted, nil
	}
}

func isLegacyClassDecodeError(err error) bool {
	if err == nil {
		return false
	}
	switch err.Error() {
	case "gob: wrong type (int) for received field .Class",
		"gob: wrong type (palace.EdgeClass) for received field .Class":
		return true
	default:
		return false
	}
}

func convertLegacySnapshot(in *legacySnapshotData) *snapshotData {
	out := &snapshotData{Name: in.Name, Memories: in.Memories, NextID: in.NextID, GraphRevision: in.GraphRevision,
		PersistenceLineageID: in.PersistenceLineageID, AppliedWALSequence: in.AppliedWALSequence,
		BrowserImports: in.BrowserImports, InstructionSnapshots: in.InstructionSnapshots,
		MemoryReceipts: in.MemoryReceipts, EmbeddingReceipts: in.EmbeddingReceipts,
		IndexRuns: in.IndexRuns, IndexReceipts: in.IndexReceipts, GraphReceipts: in.GraphReceipts,
		MaintenanceReceipts: in.MaintenanceReceipts, AutoEmbeds: in.AutoEmbeds,
		OutEdges: convertLegacyEdges(in.OutEdges), InEdges: convertLegacyEdges(in.InEdges)}
	return out
}

func convertLegacyEdges(in map[int64][]*legacyGraphEdge) map[int64][]*Edge {
	if in == nil {
		return nil
	}
	out := make(map[int64][]*Edge, len(in))
	for bucket, edges := range in {
		converted := make([]*Edge, 0, len(edges))
		for _, edge := range edges {
			if edge == nil {
				converted = append(converted, nil)
				continue
			}
			converted = append(converted, &Edge{SourceID: edge.SourceID, TargetID: edge.TargetID,
				RelationType: edge.RelationType, Class: EdgeClass(edge.Class), Strength: edge.Strength,
				CreatedAt: edge.CreatedAt, CreatedBy: edge.CreatedBy, Bidirectional: edge.Bidirectional,
				Metadata: edge.Metadata, AuthoredBy: edge.AuthoredBy})
		}
		out[bucket] = converted
	}
	return out
}
