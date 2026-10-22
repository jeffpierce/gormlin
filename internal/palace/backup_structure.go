package palace

// backup_structure.go — the count set contracts/catalog/palace-backup.v1.md's
// "What verification compares" section defines, plus the set-level digest
// framing. Split from the canonical per-database rendering in
// backup_structure_render.go to stay inside the 300-line rule; both files
// carry this same provenance header.
//
// PROVENANCE: the set-level digest framing (`name\x00length\x00bytes` over
// the set's files in ascending name) is lifted from
// gormlin-app/internal/palace/migration_rehearsal.go (`rehearsalFileDigest`),
// quarry commit db473fe6225d9a91db429be4e9971df576db17d7, 2026-09-21. That is
// the one plausible "structural comparison or digest helper" the backup
// contract names as the exception to "no file in this subsystem is a port"
// (palace-backup.v1.md:263-266). Divergences from the quarry helper:
//   - the quarry frames raw file bytes only (byte-level parity); this file
//     adds a second, independent framing over each database's canonical
//     STRUCTURAL rendering (backup_structure_render.go), because ruling-
//     required equality must hold independently of encoding, not just of
//     bytes.
//   - the quarry samples up to 32 records/claims into a JSON report
//     (BackupRestoreSnapshot.RecordSamples/SemanticClaimSamples); this file
//     never samples — the structure digest is complete over every memory and
//     every edge row, and a mismatch is localized by the first differing
//     memory ID or edge triple (backup_structure_render.go) instead of a
//     sample list, because a W receipt may not carry memory bodies
//     (palace-backup.v1.md:145-154).

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// backupCounts is the count set the contract compares. It never carries a
// memory subject, content, keyword or vector.
type backupCounts struct {
	Memories             int
	VectorMemories       int
	EdgesByClass         map[EdgeClass]int
	BrowserImports       int
	InstructionSnapshots int
	MemoryReceipts       int
	EmbeddingReceipts    int
	AutoEmbeds           int
	GraphReceipts        int
	IndexReceipts        int
	IndexRuns            int
	MaintenanceReceipts  int
	NextID               int64
	GraphRevision        uint64
}

func addBackupCounts(a, b backupCounts) backupCounts {
	out := backupCounts{
		Memories: a.Memories + b.Memories, VectorMemories: a.VectorMemories + b.VectorMemories,
		BrowserImports: a.BrowserImports + b.BrowserImports, InstructionSnapshots: a.InstructionSnapshots + b.InstructionSnapshots,
		MemoryReceipts: a.MemoryReceipts + b.MemoryReceipts, EmbeddingReceipts: a.EmbeddingReceipts + b.EmbeddingReceipts,
		AutoEmbeds:    a.AutoEmbeds + b.AutoEmbeds,
		GraphReceipts: a.GraphReceipts + b.GraphReceipts, IndexReceipts: a.IndexReceipts + b.IndexReceipts,
		IndexRuns: a.IndexRuns + b.IndexRuns, MaintenanceReceipts: a.MaintenanceReceipts + b.MaintenanceReceipts,
		NextID: a.NextID + b.NextID, GraphRevision: a.GraphRevision + b.GraphRevision,
		EdgesByClass: map[EdgeClass]int{},
	}
	for class, n := range a.EdgesByClass {
		out.EdgesByClass[class] += n
	}
	for class, n := range b.EdgesByClass {
		out.EdgesByClass[class] += n
	}
	return out
}

// countSnapshot walks one decoded snapshot and reports the count set. It
// takes no Store lock: the snapshot is already a detached decode, never the
// Store's own cached copy.
func countSnapshot(snap *snapshotData) backupCounts {
	out := backupCounts{EdgesByClass: map[EdgeClass]int{}, NextID: snap.NextID, GraphRevision: snap.GraphRevision}
	for id, memory := range snap.Memories {
		if memory == nil || memory.ID != id {
			continue
		}
		out.Memories++
		if finiteVector(memory.Vector) {
			out.VectorMemories++
		}
	}
	for _, edges := range snap.OutEdges {
		for _, edge := range edges {
			if edge == nil {
				continue
			}
			out.EdgesByClass[edge.Class]++
		}
	}
	out.BrowserImports = len(snap.BrowserImports)
	out.InstructionSnapshots = len(snap.InstructionSnapshots)
	out.MemoryReceipts = len(snap.MemoryReceipts)
	out.EmbeddingReceipts = len(snap.EmbeddingReceipts)
	out.AutoEmbeds = len(snap.AutoEmbeds)
	out.GraphReceipts = len(snap.GraphReceipts)
	out.IndexReceipts = len(snap.IndexReceipts)
	out.IndexRuns = len(snap.IndexRuns)
	out.MaintenanceReceipts = len(snap.MaintenanceReceipts)
	return out
}

// finiteVector reports a non-empty vector with every component finite. A
// missing or non-finite vector is not counted, matching the contract's
// reason: a snapshot can round-trip every record while silently dropping or
// corrupting embeddings, which must not look healthy by record count alone.
func finiteVector(vector []float32) bool {
	if len(vector) == 0 {
		return false
	}
	for _, component := range vector {
		f := float64(component)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
	}
	return true
}

// compareCounts reports every count key that differs, in a stable order, so
// a mismatch is reproducible across two runs over the same two snapshots.
func compareCounts(a, b backupCounts) []string {
	var keys []string
	add := func(key string, av, bv int64) {
		if av != bv {
			keys = append(keys, key)
		}
	}
	add("memories", int64(a.Memories), int64(b.Memories))
	add("vector_memories", int64(a.VectorMemories), int64(b.VectorMemories))
	add("browser_imports", int64(a.BrowserImports), int64(b.BrowserImports))
	add("instruction_snapshots", int64(a.InstructionSnapshots), int64(b.InstructionSnapshots))
	add("memory_receipts", int64(a.MemoryReceipts), int64(b.MemoryReceipts))
	add("embedding_receipts", int64(a.EmbeddingReceipts), int64(b.EmbeddingReceipts))
	add("auto_embeds", int64(a.AutoEmbeds), int64(b.AutoEmbeds))
	add("graph_receipts", int64(a.GraphReceipts), int64(b.GraphReceipts))
	add("index_receipts", int64(a.IndexReceipts), int64(b.IndexReceipts))
	add("index_runs", int64(a.IndexRuns), int64(b.IndexRuns))
	add("maintenance_receipts", int64(a.MaintenanceReceipts), int64(b.MaintenanceReceipts))
	add("next_id", a.NextID, b.NextID)
	add("graph_revision", int64(a.GraphRevision), int64(b.GraphRevision))
	classes := map[EdgeClass]struct{}{}
	for class := range a.EdgesByClass {
		classes[class] = struct{}{}
	}
	for class := range b.EdgesByClass {
		classes[class] = struct{}{}
	}
	ordered := make([]EdgeClass, 0, len(classes))
	for class := range classes {
		ordered = append(ordered, class)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for _, class := range ordered {
		add(fmt.Sprintf("edges_class_%d", int(class)), int64(a.EdgesByClass[class]), int64(b.EdgesByClass[class]))
	}
	return keys
}

func countsToWireEdges(in map[EdgeClass]int) map[string]int {
	out := make(map[string]int, len(in))
	for class, n := range in {
		out[fmt.Sprintf("%d", int(class))] = n
	}
	return out
}

func hexEncode(sum []byte) string {
	const hextable = "0123456789abcdef"
	out := make([]byte, len(sum)*2)
	for i, b := range sum {
		out[i*2] = hextable[b>>4]
		out[i*2+1] = hextable[b&0x0f]
	}
	return string(out)
}

// setStructureDigest combines each database's structural render
// (backup_structure_render.go) into one set-level digest, framed
// name\x00length\x00bytes in ascending database name — the quarry's own
// set-digest framing, extended here to structural renders instead of raw
// file bytes (see the file header).
func setStructureDigest(renders map[string][]byte) string {
	names := make([]string, 0, len(renders))
	for name := range renders {
		names = append(names, name)
	}
	sort.Strings(names)
	hash := sha256.New()
	for _, name := range names {
		frameInto(hash, name, renders[name])
	}
	return hexEncode(hash.Sum(nil))
}

func frameInto(hash interface{ Write([]byte) (int, error) }, name string, payload []byte) {
	_, _ = hash.Write([]byte(name))
	_, _ = hash.Write([]byte{0})
	length := make([]byte, 8)
	binary.BigEndian.PutUint64(length, uint64(len(payload)))
	_, _ = hash.Write(length)
	_, _ = hash.Write(payload)
}
