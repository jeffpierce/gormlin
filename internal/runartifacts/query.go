package runartifacts

import (
	"context"
	"sort"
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

func (s *Store) QueryRunArtifacts(ctx context.Context, endpoint seam.SurfaceEndpoint, request seam.RunArtifactsQuery) (seam.RunArtifactsReply, error) {
	if s == nil || s.mem == nil || request.RunID == "" {
		return seam.RunArtifactsReply{}, artifactError("query_shape", "A run artifact query requires an exact run.")
	}
	var snapshot catalogSnapshot
	if request.SnapshotID == "" {
		var err error
		snapshot, err = s.createSnapshot(ctx, endpoint, request.RunID)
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
	files := append([]seam.RunArtifactFile{}, snapshot.Files[offset:end]...)
	reply := seam.RunArtifactsReply{RunID: snapshot.RunID, SnapshotID: snapshot.SnapshotID, CatalogRevision: snapshot.Revision, ObservedAt: snapshot.ObservedAt, FileCount: snapshot.FileCount, UncommittedCount: snapshot.UncommittedCount, ResourceCount: snapshot.ResourceCount, SourceSetID: snapshot.SourceSetID, SourceSetDigest: snapshot.SourceSetDigest, Files: files, Resources: append([]seam.RunArtifactResource{}, snapshot.Resources...), OpenReceipts: append([]seam.RunArtifactsOpenReceipt{}, snapshot.OpenReceipts...), Issues: append([]seam.RunArtifactIssue{}, snapshot.Issues...), HasMore: end < len(snapshot.Files)}
	if reply.HasMore {
		reply.NextCursor = encodeCursor(end)
	}
	return reply, nil
}

func (s *Store) createSnapshot(ctx context.Context, endpoint seam.SurfaceEndpoint, runID seam.OpaqueID) (catalogSnapshot, error) {
	var out catalogSnapshot
	agentNames := s.readRunAgentNames(ctx, endpoint, runID)
	observations, err := s.observeRunPaths(ctx, endpoint, runID)
	if err != nil {
		return out, err
	}
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
			return out, err
		}
	}
	run, err := s.sources.ReadRun(ctx, runID)
	if err != nil {
		return out, err
	}
	principal, revision := run.Principal, run.Revision
	if principal != string(endpoint.PrincipalID) {
		return out, artifactError("query_principal", "The selected run belongs to another principal.")
	}
	out = catalogSnapshot{RunID: runID, SnapshotID: seam.NewOpaqueID(), Revision: revision, ObservedAt: time.Now().UTC(), Files: []seam.RunArtifactFile{}, Resources: []seam.RunArtifactResource{}, OpenReceipts: []seam.RunArtifactsOpenReceipt{}, Issues: []seam.RunArtifactIssue{}}
	if err = s.readPublishedFiles(ctx, runID, principal, observations, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "publications", Code: "source_read_failed"})
	}
	if err = s.readReviewProposals(ctx, runID, principal, observations, agentNames, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Code: "source_read_failed"})
	}
	if err = s.readLogExports(ctx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "dag_logs", Code: "source_read_failed"})
	}
	if err = s.readJobOutputs(ctx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "job_output", Code: "source_read_failed"})
	}
	if err = s.readTranscriptExports(ctx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "transcripts", Code: "source_read_failed"})
	}
	if err = s.readOpenReceipts(ctx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "open_actions", Code: "source_read_failed"})
	}
	sort.Slice(out.Files, func(i, j int) bool {
		if out.Files[i].Group != out.Files[j].Group {
			return out.Files[i].Group < out.Files[j].Group
		}
		if out.Files[i].LocationID != out.Files[j].LocationID {
			return out.Files[i].LocationID < out.Files[j].LocationID
		}
		return out.Files[i].Path < out.Files[j].Path
	})
	out.FileCount = intPtr(len(out.Files))
	out.UncommittedCount = intPtr(countGroup(out.Files, seam.RunArtifactUncommitted))
	out.ResourceCount = intPtr(len(out.Resources))
	if fileMembershipIncomplete(out.Issues, "publications", "review", "dag_logs", "job_output", "transcripts") {
		out.FileCount = nil
	}
	if uncommittedMembershipIncomplete(out.Issues) {
		out.UncommittedCount = nil
	}
	if resourceReadIncomplete(out.Issues, "job_output", "transcripts") {
		out.ResourceCount = nil
	}
	if out.UncommittedCount != nil && *out.UncommittedCount > 0 {
		out.SourceSetID = seam.NewOpaqueID()
		out.SourceSetDigest = sourceSetDigest(out.Files)
	}
	s.mem.putSnapshot(seam.OpaqueID(principal), out)
	s.log.InfoContext(ctx, "run artifact catalog snapshot built", "run_id", runID, "snapshot_id", out.SnapshotID,
		"catalog_revision", revision, "files", len(out.Files), "resources", len(out.Resources), "issues", len(out.Issues))
	return out, nil
}

func (s *Store) readSnapshot(ctx context.Context, endpoint seam.SurfaceEndpoint, runID, snapshotID seam.OpaqueID) (catalogSnapshot, error) {
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
			return catalogSnapshot{}, err
		}
	}
	rec, ok := s.mem.snapshot(snapshotID, runID)
	if !ok {
		s.log.WarnContext(ctx, "run artifact snapshot not found", "run_id", runID, "snapshot_id", snapshotID, "decision", "snapshot_unavailable")
		return catalogSnapshot{}, artifactError("snapshot_unavailable", "The selected snapshot is no longer available; query the run again.")
	}
	if rec.Principal != endpoint.PrincipalID {
		return catalogSnapshot{}, artifactError("query_principal", "The selected snapshot belongs to another principal.")
	}
	return rec.Snapshot, nil
}
