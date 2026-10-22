package palace

// backup_wire.go — conversions between this package's private backup types
// and internal/seam's wire shapes. No quarry file corresponds to any of
// this: the quarry has no receipt at all.

import "github.com/jeffpierce/gormlin/internal/seam"

func countsToWire(in backupCounts) seam.PalaceBackupCounts {
	return seam.PalaceBackupCounts{
		Memories: in.Memories, VectorMemories: in.VectorMemories, EdgesByClass: countsToWireEdges(in.EdgesByClass),
		BrowserImports: in.BrowserImports, InstructionSnapshots: in.InstructionSnapshots,
		MemoryReceipts: in.MemoryReceipts, EmbeddingReceipts: in.EmbeddingReceipts, AutoEmbeds: in.AutoEmbeds, GraphReceipts: in.GraphReceipts,
		IndexReceipts: in.IndexReceipts, IndexRuns: in.IndexRuns, MaintenanceReceipts: in.MaintenanceReceipts,
		NextID: in.NextID, GraphRevision: in.GraphRevision}
}

func edgeTripleToWire(in *PalaceBackupEdgeTripleLocal) *seam.PalaceBackupEdgeTriple {
	if in == nil {
		return nil
	}
	return &seam.PalaceBackupEdgeTriple{SourceID: in.SourceID, TargetID: in.TargetID, RelationType: in.RelationType, Class: int(in.Class)}
}

func backupReceiptToWire(receipt backupReceipt, replayed bool) seam.PalaceBackupReceipt {
	databases := make([]seam.PalaceBackupDatabaseResult, 0, len(receipt.Databases))
	for _, db := range receipt.Databases {
		databases = append(databases, seam.PalaceBackupDatabaseResult{Database: db.Database,
			GenerationSequence: db.GenerationSequence, GenerationDigest: db.GenerationDigest, GraphRevision: db.GraphRevision,
			LineageID: db.LineageID, SnapshotSequence: db.SnapshotSequence, AppliedSequence: db.AppliedSequence,
			WALBaseSequence: db.WALBaseSequence, WALHighestSequence: db.WALHighestSequence})
	}
	artifacts := make([]seam.PalaceBackupArtifact, 0, len(receipt.Artifacts))
	for _, artifact := range receipt.Artifacts {
		artifacts = append(artifacts, seam.PalaceBackupArtifact{Database: artifact.Database, FileName: artifact.FileName, Bytes: artifact.Bytes, SHA256: artifact.SHA256})
	}
	return seam.PalaceBackupReceipt{
		FormatVersion: receipt.FormatVersion, ManifestDigest: receipt.ManifestDigest,
		CommandID: receipt.CommandID, RequestDigest: receipt.RequestDigest, Action: receipt.Action, SetID: receipt.SetID,
		Databases: databases, Artifacts: artifacts, ByteDigest: receipt.ByteDigest, StructureDigest: receipt.StructureDigest,
		Counts: countsToWire(receipt.Counts), VerifyOK: receipt.VerifyOK, VerifyCause: receipt.VerifyCause,
		MismatchKeys: append([]string(nil), receipt.MismatchKeys...), FirstDiffMemory: receipt.FirstDiffMemoryID,
		FirstDiffEdge: edgeTripleToWire(receipt.FirstDiffEdge), TargetPath: receipt.TargetPath, SavedAt: receipt.SavedAt,
		Replayed: replayed,
	}
}

func backupSummaryToWire(receipt backupReceipt) seam.PalaceBackupSetSummary {
	databases := make([]string, 0, len(receipt.Databases))
	for _, db := range receipt.Databases {
		databases = append(databases, db.Database)
	}
	artifacts := make([]seam.PalaceBackupArtifact, 0, len(receipt.Artifacts))
	for _, artifact := range receipt.Artifacts {
		artifacts = append(artifacts, seam.PalaceBackupArtifact{Database: artifact.Database, FileName: artifact.FileName, Bytes: artifact.Bytes, SHA256: artifact.SHA256})
	}
	return seam.PalaceBackupSetSummary{FormatVersion: receipt.FormatVersion, ManifestDigest: receipt.ManifestDigest,
		SetID: receipt.SetID, CommandID: receipt.CommandID, Databases: databases,
		Artifacts: artifacts, ByteDigest: receipt.ByteDigest, StructureDigest: receipt.StructureDigest,
		LastVerifyOK: receipt.VerifyOK, LastVerifyAt: receipt.SavedAt, SavedAt: receipt.SavedAt}
}
