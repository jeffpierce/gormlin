package palace

// backup_structure_render.go — canonical order-fixed rendering of one
// database's decoded state, and first-difference localization between two
// snapshots. Split from backup_structure.go (counts and set-level digest
// framing) to stay inside the 300-line rule; see that file for the
// provenance header both files share.

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

const rfc3339NanoBackup = "2006-01-02T15:04:05.999999999Z07:00"

// canonicalRenderDatabase renders one database's decoded state as the
// order-fixed byte stream the contract requires: every memory in ascending
// ID with its full field stream, every edge row in outgoing-index order
// (ascending source, target, relation type, class, creation time, strength;
// graphEdgeLess is graph_query.go's one definition of that order, reused
// rather than restated), then NextID and GraphRevision.
func canonicalRenderDatabase(database string, snap *snapshotData) []byte {
	buf := make([]byte, 0, 4096)
	buf = appendField(buf, "db", database)
	for _, id := range sortedMemoryIDs(snap) {
		buf = appendMemory(buf, snap.Memories[id])
	}
	for _, edge := range sortedEdges(snap) {
		buf = appendEdge(buf, edge)
	}
	jobIDs := make([]int64, 0, len(snap.AutoEmbeds))
	for id := range snap.AutoEmbeds {
		jobIDs = append(jobIDs, id)
	}
	sort.Slice(jobIDs, func(i, j int) bool { return jobIDs[i] < jobIDs[j] })
	for _, id := range jobIDs {
		job := snap.AutoEmbeds[id]
		buf = appendField(buf, "auto.id", fmt.Sprintf("%d", id))
		buf = appendField(buf, "auto.updated_at", job.UpdatedAt)
		buf = appendField(buf, "auto.command_id", job.CommandID)
		buf = appendField(buf, "auto.state", job.State)
		buf = appendField(buf, "auto.cause", job.Cause)
	}
	buf = appendField(buf, "next_id", fmt.Sprintf("%d", snap.NextID))
	buf = appendField(buf, "graph_revision", fmt.Sprintf("%d", snap.GraphRevision))
	return buf
}

func structureDigestOf(database string, snap *snapshotData) string {
	sum := sha256.Sum256(canonicalRenderDatabase(database, snap))
	return hexEncode(sum[:])
}

func appendMemory(buf []byte, m *Memory) []byte {
	buf = appendField(buf, "m.id", fmt.Sprintf("%d", m.ID))
	buf = appendField(buf, "m.created", m.CreatedAt.UTC().Format(rfc3339NanoBackup))
	buf = appendField(buf, "m.updated", m.UpdatedAt.UTC().Format(rfc3339NanoBackup))
	buf = appendField(buf, "m.instance", m.InstanceID)
	buf = appendField(buf, "m.project", joinBackup(m.Project))
	buf = appendField(buf, "m.type", m.MemoryType)
	buf = appendField(buf, "m.subject", m.Subject)
	buf = appendField(buf, "m.content", m.Content)
	buf = appendField(buf, "m.keywords", joinBackup(m.Keywords))
	buf = appendField(buf, "m.tags", joinBackup(m.Tags))
	buf = appendField(buf, "m.foundational", fmt.Sprintf("%v", m.Foundational))
	buf = appendField(buf, "m.archived", fmt.Sprintf("%v", m.IsArchived))
	buf = appendField(buf, "m.access_count", fmt.Sprintf("%d", m.AccessCount))
	buf = appendField(buf, "m.last_accessed", m.LastAccessed.UTC().Format(rfc3339NanoBackup))
	buf = appendVector(buf, m.Vector)
	buf = appendField(buf, "m.source_type", m.SourceType)
	buf = appendField(buf, "m.source_context", m.SourceContext)
	buf = appendField(buf, "m.source_session", m.SourceSessionID)
	if m.ExpiresAt != nil {
		buf = appendField(buf, "m.expires_at", m.ExpiresAt.UTC().Format(rfc3339NanoBackup))
	} else {
		buf = appendField(buf, "m.expires_at", "")
	}
	buf = appendField(buf, "m.private", fmt.Sprintf("%v", m.Private))
	buf = appendField(buf, "m.allowed_instances", joinBackup(m.AllowedInstances))
	buf = appendField(buf, "m.embed_model", m.EmbedModel)
	buf = appendField(buf, "m.embed_model_version", m.EmbedModelVersion)
	buf = appendField(buf, "m.embed_model_digest", m.EmbedModelDigest)
	// Writer stamps render only when present, so a legacy row (nil stamps)
	// renders exactly as it did before writer tracking and old digests hold.
	buf = appendStampField(buf, "m.created_by", m.CreatedBy)
	buf = appendStampField(buf, "m.updated_by", m.UpdatedBy)
	return buf
}

func appendEdge(buf []byte, e *Edge) []byte {
	buf = appendField(buf, "e.source", fmt.Sprintf("%d", e.SourceID))
	buf = appendField(buf, "e.target", fmt.Sprintf("%d", e.TargetID))
	buf = appendField(buf, "e.relation", e.RelationType)
	buf = appendField(buf, "e.class", fmt.Sprintf("%d", int(e.Class)))
	buf = appendField(buf, "e.created", e.CreatedAt.UTC().Format(rfc3339NanoBackup))
	buf = appendField(buf, "e.created_by", e.CreatedBy)
	buf = appendField(buf, "e.bidirectional", fmt.Sprintf("%v", e.Bidirectional))
	buf = appendField(buf, "e.strength", fmt.Sprintf("%g", e.Strength))
	buf = appendStampField(buf, "e.authored_by", e.AuthoredBy)
	return buf
}

func joinBackup(values []string) string {
	out := ""
	for i, v := range values {
		if i > 0 {
			out += "\x1f"
		}
		out += v
	}
	return out
}

func appendVector(buf []byte, vector []float32) []byte {
	buf = appendField(buf, "m.vector_len", fmt.Sprintf("%d", len(vector)))
	tmp := make([]byte, 4)
	for _, component := range vector {
		binary.BigEndian.PutUint32(tmp, math.Float32bits(component))
		buf = append(buf, tmp...)
	}
	return buf
}

// appendField frames one named field as name\x00len(value)\x00value.
func appendField(buf []byte, name, value string) []byte {
	buf = append(buf, name...)
	buf = append(buf, 0)
	buf = binary.BigEndian.AppendUint64(buf, uint64(len(value)))
	buf = append(buf, value...)
	return buf
}

func sortedMemoryIDs(snap *snapshotData) []int64 {
	ids := make([]int64, 0, len(snap.Memories))
	for id, memory := range snap.Memories {
		if memory != nil && memory.ID == id {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedEdges(snap *snapshotData) []*Edge {
	out := make([]*Edge, 0, len(snap.OutEdges))
	for _, bucket := range snap.OutEdges {
		for _, edge := range bucket {
			if edge != nil {
				out = append(out, edge)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return graphEdgeLess(out[i], out[j]) })
	return out
}

// PalaceBackupEdgeTripleLocal mirrors seam.PalaceBackupEdgeTriple; kept
// package-local so this file never imports internal/seam.
type PalaceBackupEdgeTripleLocal struct {
	SourceID     int64
	TargetID     int64
	RelationType string
	Class        EdgeClass
}

// firstDifference walks two snapshots' ascending memory IDs and outgoing
// edges together and reports the first identity where they disagree, so a
// mismatch is localized without ever comparing or emitting a memory subject,
// content, keyword or vector in the result.
func firstDifference(a, b *snapshotData) (*int64, *PalaceBackupEdgeTripleLocal) {
	aIDs, bIDs := sortedMemoryIDs(a), sortedMemoryIDs(b)
	i, j := 0, 0
	for i < len(aIDs) || j < len(bIDs) {
		switch {
		case i >= len(aIDs):
			id := bIDs[j]
			return &id, nil
		case j >= len(bIDs):
			id := aIDs[i]
			return &id, nil
		case aIDs[i] != bIDs[j]:
			id := aIDs[i]
			if bIDs[j] < id {
				id = bIDs[j]
			}
			return &id, nil
		default:
			if !memoriesEqual(a.Memories[aIDs[i]], b.Memories[bIDs[j]]) {
				id := aIDs[i]
				return &id, nil
			}
			i, j = i+1, j+1
		}
	}
	aEdges, bEdges := sortedEdges(a), sortedEdges(b)
	for k := 0; k < len(aEdges) || k < len(bEdges); k++ {
		var left, right *Edge
		if k < len(aEdges) {
			left = aEdges[k]
		}
		if k < len(bEdges) {
			right = bEdges[k]
		}
		if left == nil || right == nil || !edgesEqual(left, right) {
			pick := left
			if pick == nil {
				pick = right
			}
			return nil, &PalaceBackupEdgeTripleLocal{SourceID: pick.SourceID, TargetID: pick.TargetID, RelationType: pick.RelationType, Class: pick.Class}
		}
	}
	return nil, nil
}

func memoriesEqual(a, b *Memory) bool {
	if a == nil || b == nil {
		return a == b
	}
	return string(appendMemory(nil, a)) == string(appendMemory(nil, b))
}

func edgesEqual(a, b *Edge) bool {
	return string(appendEdge(nil, a)) == string(appendEdge(nil, b))
}
