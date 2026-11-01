package palace

import (
	"net/url"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cloneSnapshot(in *snapshotData) *snapshotData {
	if in == nil {
		return &snapshotData{Memories: map[int64]*Memory{}, NextID: 1,
			OutEdges: map[int64][]*Edge{}, InEdges: map[int64][]*Edge{},
			BrowserImports: map[string]browserAnswerImport{}, InstructionSnapshots: map[string]instructionSnapshot{},
			MemoryReceipts: map[string]memoryMutationReceipt{}, EmbeddingReceipts: map[string]semanticEmbeddingReceipt{}, IndexRuns: map[string]indexRun{}, IndexReceipts: map[string]indexCommandReceipt{}, GraphReceipts: map[string]graphMutationReceipt{},
			MaintenanceReceipts: map[string]maintenanceReceipt{}, AutoEmbeds: map[int64]autoEmbedJob{}}
	}
	out := &snapshotData{Name: in.Name, NextID: in.NextID, GraphRevision: in.GraphRevision,
		PersistenceLineageID: in.PersistenceLineageID, AppliedWALSequence: in.AppliedWALSequence,
		Memories: map[int64]*Memory{}, OutEdges: map[int64][]*Edge{},
		InEdges: map[int64][]*Edge{}, BrowserImports: map[string]browserAnswerImport{}, InstructionSnapshots: map[string]instructionSnapshot{},
		MemoryReceipts: map[string]memoryMutationReceipt{}, EmbeddingReceipts: map[string]semanticEmbeddingReceipt{}, IndexRuns: map[string]indexRun{}, IndexReceipts: map[string]indexCommandReceipt{}, GraphReceipts: map[string]graphMutationReceipt{},
		MaintenanceReceipts: map[string]maintenanceReceipt{}, AutoEmbeds: map[int64]autoEmbedJob{}}
	for id, memory := range in.Memories {
		if memory == nil {
			out.Memories[id] = nil
			continue
		}
		copyMemory := detached(*memory)
		out.Memories[id] = &copyMemory
	}
	for key, imported := range in.BrowserImports {
		out.BrowserImports[key] = imported
	}
	for digest, instruction := range in.InstructionSnapshots {
		out.InstructionSnapshots[digest] = instruction
	}
	for commandID, receipt := range in.MemoryReceipts {
		receipt.Memory = detached(receipt.Memory)
		out.MemoryReceipts[commandID] = receipt
	}
	for commandID, receipt := range in.EmbeddingReceipts {
		out.EmbeddingReceipts[commandID] = receipt
	}
	for id, job := range in.AutoEmbeds {
		out.AutoEmbeds[id] = job
	}
	for runID, run := range in.IndexRuns {
		out.IndexRuns[runID] = cloneIndexRun(run)
	}
	for commandID, receipt := range in.IndexReceipts {
		out.IndexReceipts[commandID] = receipt
	}
	for commandID, receipt := range in.GraphReceipts {
		out.GraphReceipts[commandID] = receipt
	}
	// The maintenance family is carried by every clone, like the four receipt
	// maps above it (palace-projection-seam.v1.md, ruling 42).
	for commandID, receipt := range in.MaintenanceReceipts {
		out.MaintenanceReceipts[commandID] = receipt
	}
	for id, edges := range in.OutEdges {
		out.OutEdges[id] = cloneEdges(edges)
	}
	for id, edges := range in.InEdges {
		out.InEdges[id] = cloneEdges(edges)
	}
	if out.NextID < 1 {
		out.NextID = 1
	}
	return out
}

func cloneEdges(edges []*Edge) []*Edge {
	if edges == nil {
		return nil
	}
	out := make([]*Edge, 0, len(edges))
	for _, edge := range edges {
		if edge == nil {
			out = append(out, nil)
			continue
		}
		copyEdge := *edge
		if edge.Metadata != nil {
			copyEdge.Metadata = make(map[string]interface{}, len(edge.Metadata))
			for key, value := range edge.Metadata {
				copyEdge.Metadata[key] = value
			}
		}
		out = append(out, &copyEdge)
	}
	return out
}

func browserImportMemory(in seam.PalaceAnswerImport, id int64, now time.Time) Memory {
	return Memory{ID: id, MemoryType: "browser_answer", Subject: in.Subject,
		Content: in.Content, Private: true, CreatedAt: now, UpdatedAt: now,
		SourceType: "web", SourceContext: webProvenance(in.ObservedURL)}
}

// webProvenance names the page a web-derived memory came from: scheme, host
// and path. Credentials, the query and the fragment are dropped because they
// can carry tokens; the memory is not framed untrusted, only attributed.
func webProvenance(observed string) string {
	u, err := url.Parse(observed)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = nil, "", "", "", false
	return u.String()
}
