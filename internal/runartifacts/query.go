package runartifacts

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const artifactPageSize = 50

type catalogSnapshot struct {
	RunID            seam.OpaqueID                  `json:"run_id"`
	SnapshotID       seam.OpaqueID                  `json:"snapshot_id"`
	Revision         int64                          `json:"catalog_revision"`
	ObservedAt       time.Time                      `json:"observed_at"`
	Files            []seam.RunArtifactFile         `json:"files"`
	Resources        []seam.RunArtifactResource     `json:"resources"`
	OpenReceipts     []seam.RunArtifactsOpenReceipt `json:"open_receipts"`
	Issues           []seam.RunArtifactIssue        `json:"issues"`
	FileCount        *int                           `json:"file_count,omitempty"`
	UncommittedCount *int                           `json:"uncommitted_count,omitempty"`
	ResourceCount    *int                           `json:"resource_count,omitempty"`
	SourceSetID      seam.OpaqueID                  `json:"source_set_id,omitempty"`
	SourceSetDigest  string                         `json:"source_set_digest,omitempty"`
}

// QueryRunArtifacts answers the first page of the run's current catalog
// (catalog_cache.go), or a later page of the exact snapshot named.
func (s *Store) QueryRunArtifacts(ctx context.Context, endpoint seam.SurfaceEndpoint, request seam.RunArtifactsQuery) (seam.RunArtifactsReply, error) {
	if s == nil || s.mem == nil || request.RunID == "" {
		return seam.RunArtifactsReply{}, artifactError("query_shape", "A run artifact query requires an exact run.")
	}
	var snapshot catalogSnapshot
	if request.SnapshotID == "" {
		var err error
		snapshot, err = s.currentSnapshot(ctx, request.RunID, request.Refresh)
		if err != nil {
			return seam.RunArtifactsReply{}, err
		}
	} else {
		var err error
		snapshot, err = s.readSnapshot(ctx, endpoint, request.RunID, request.SnapshotID)
		if err != nil {
			return seam.RunArtifactsReply{}, err
		}
	}
	offset, err := decodeCursor(request.Cursor)
	if err != nil {
		return seam.RunArtifactsReply{}, artifactError("query_cursor", "The artifact page cursor is invalid.")
	}
	if offset > len(snapshot.Files) {
		return seam.RunArtifactsReply{}, artifactError("query_cursor", "The artifact page cursor is outside this snapshot.")
	}
	end := min(offset+artifactPageSize, len(snapshot.Files))
	files := cloneArtifactFiles(snapshot.Files[offset:end])
	reply := seam.RunArtifactsReply{RunID: snapshot.RunID, SnapshotID: snapshot.SnapshotID, CatalogRevision: snapshot.Revision, ObservedAt: snapshot.ObservedAt, FileCount: snapshot.FileCount, UncommittedCount: snapshot.UncommittedCount, ResourceCount: snapshot.ResourceCount, SourceSetID: snapshot.SourceSetID, SourceSetDigest: snapshot.SourceSetDigest, Files: files, Resources: append([]seam.RunArtifactResource{}, snapshot.Resources...), OpenReceipts: append([]seam.RunArtifactsOpenReceipt{}, snapshot.OpenReceipts...), Issues: append([]seam.RunArtifactIssue{}, snapshot.Issues...), HasMore: end < len(snapshot.Files)}
	if reply.HasMore {
		reply.NextCursor = encodeCursor(end)
	}
	return reply, nil
}

func (s *Store) readSnapshot(ctx context.Context, endpoint seam.SurfaceEndpoint, runID, snapshotID seam.OpaqueID) (catalogSnapshot, error) {
	rec, ok := s.mem.snapshot(snapshotID, runID)
	if !ok {
		s.log.InfoContext(ctx, "run artifact snapshot not found", "receipt", true, "run_id", runID, "snapshot_id", snapshotID, "decision", "snapshot_unavailable")
		return catalogSnapshot{}, artifactError("snapshot_unavailable", "The selected snapshot is no longer available; query the run again.")
	}
	return rec.Snapshot, nil
}
