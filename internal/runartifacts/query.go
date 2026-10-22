package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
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
	if s == nil || s.ledger == nil || request.RunID == "" {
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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
			return out, err
		}
	}
	var principal, parent, standing, head, bindingRaw string
	var generation, revision int64
	if err = tx.QueryRow(ctx, `SELECT principal_id,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,parent_binding_json,revision FROM dag_runs WHERE run_id=?`, string(runID)).Scan(&principal, &parent, &standing, &head, &generation, &bindingRaw, &revision); err != nil {
		return out, err
	}
	if principal != string(endpoint.PrincipalID) {
		return out, artifactError("query_principal", "The selected run belongs to another principal.")
	}
	out = catalogSnapshot{RunID: runID, SnapshotID: seam.NewOpaqueID(), Revision: revision, ObservedAt: time.Now().UTC(), Files: []seam.RunArtifactFile{}, Resources: []seam.RunArtifactResource{}, OpenReceipts: []seam.RunArtifactsOpenReceipt{}, Issues: []seam.RunArtifactIssue{}}
	if err = s.readPublishedFiles(ctx, tx, out.SnapshotID, runID, principal, observations, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "publications", Code: "source_read_failed"})
	}
	if err = s.readReviewProposals(ctx, tx, runID, principal, observations, agentNames, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Code: "source_read_failed"})
	}
	if err = s.readLogExports(ctx, tx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "dag_logs", Code: "source_read_failed"})
	}
	if err = s.readJobOutputs(ctx, tx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "job_output", Code: "source_read_failed"})
	}
	if err = s.readTranscriptExports(ctx, tx, runID, principal, &out); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "transcripts", Code: "source_read_failed"})
	}
	if err = s.readOpenReceipts(ctx, tx, runID, principal, &out); err != nil {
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
	issuesRaw, _ := json.Marshal(out.Issues)
	state := "complete"
	if len(out.Issues) > 0 {
		state = "partial"
	}
	_, err = tx.Exec(ctx, `INSERT INTO run_artifact_catalog_snapshots(snapshot_id,principal_id,run_id,catalog_revision,observed_at,state,file_count,uncommitted_count,resource_count,source_set_id,source_set_digest,source_set_state,issues_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(out.SnapshotID), principal, string(runID), revision, out.ObservedAt.Format(time.RFC3339Nano), state, nullableInt(out.FileCount), nullableInt(out.UncommittedCount), nullableInt(out.ResourceCount), string(out.SourceSetID), out.SourceSetDigest, sourceSetState(out.SourceSetID), string(issuesRaw))
	if err != nil {
		return catalogSnapshot{}, err
	}
	for i, file := range out.Files {
		raw, _ := json.Marshal(file)
		if _, err = tx.Exec(ctx, `INSERT INTO run_artifact_catalog_files(snapshot_id,ordinal,artifact_id,entry_json) VALUES(?,?,?,?)`, string(out.SnapshotID), i+1, string(file.ArtifactID), string(raw)); err != nil {
			return catalogSnapshot{}, err
		}
	}
	for i, resource := range out.Resources {
		raw, _ := json.Marshal(resource)
		if _, err = tx.Exec(ctx, `INSERT INTO run_artifact_catalog_resources(snapshot_id,ordinal,resource_id,entry_json) VALUES(?,?,?,?)`, string(out.SnapshotID), i+1, string(resource.ResourceID), string(raw)); err != nil {
			return catalogSnapshot{}, err
		}
	}
	for i, receipt := range out.OpenReceipts {
		raw, _ := json.Marshal(receipt)
		if _, err = tx.Exec(ctx, `INSERT INTO run_artifact_catalog_open_receipts(snapshot_id,ordinal,command_id,receipt_json) VALUES(?,?,?,?)`, string(out.SnapshotID), i+1, string(receipt.CommandID), string(raw)); err != nil {
			return catalogSnapshot{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return catalogSnapshot{}, err
	}
	_ = parent
	_ = standing
	_ = head
	_ = generation
	_ = bindingRaw
	return out, nil
}

func (s *Store) readSnapshot(ctx context.Context, endpoint seam.SurfaceEndpoint, runID, snapshotID seam.OpaqueID) (catalogSnapshot, error) {
	out := catalogSnapshot{Files: []seam.RunArtifactFile{}, Resources: []seam.RunArtifactResource{}, OpenReceipts: []seam.RunArtifactsOpenReceipt{}, Issues: []seam.RunArtifactIssue{}}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
			return out, err
		}
	}
	var principal, observed, state, issues, sourceID, sourceDigest string
	var nullableFiles, nullableUncommitted, nullableResources sql.NullInt64
	err = tx.QueryRow(ctx, `SELECT principal_id,observed_at,catalog_revision,state,file_count,uncommitted_count,resource_count,issues_json,source_set_id,source_set_digest FROM run_artifact_catalog_snapshots WHERE snapshot_id=? AND run_id=?`, string(snapshotID), string(runID)).Scan(&principal, &observed, &out.Revision, &state, &nullableFiles, &nullableUncommitted, &nullableResources, &issues, &sourceID, &sourceDigest)
	if err != nil {
		return out, err
	}
	if principal != string(endpoint.PrincipalID) {
		return out, artifactError("query_principal", "The selected snapshot belongs to another principal.")
	}
	out.RunID, out.SnapshotID = runID, snapshotID
	out.ObservedAt, _ = time.Parse(time.RFC3339Nano, observed)
	out.FileCount = nullableIntPointer(nullableFiles)
	out.UncommittedCount = nullableIntPointer(nullableUncommitted)
	out.ResourceCount = nullableIntPointer(nullableResources)
	out.SourceSetID = seam.OpaqueID(sourceID)
	out.SourceSetDigest = sourceDigest
	_ = json.Unmarshal([]byte(issues), &out.Issues)
	if state == "partial" { /* The retained partial rows and issues are returned with null counts. */
	}
	rows, err := tx.Query(ctx, `SELECT entry_json FROM run_artifact_catalog_files WHERE snapshot_id=? ORDER BY ordinal`, string(snapshotID))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var raw string
		var item seam.RunArtifactFile
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return out, err
		}
		if json.Unmarshal([]byte(raw), &item) != nil {
			rows.Close()
			return out, artifactError("snapshot_corrupt", "The retained artifact catalog entry is invalid.")
		}
		out.Files = append(out.Files, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	r, err := tx.Query(ctx, `SELECT entry_json FROM run_artifact_catalog_resources WHERE snapshot_id=? ORDER BY ordinal`, string(snapshotID))
	if err != nil {
		return out, err
	}
	for r.Next() {
		var raw string
		var item seam.RunArtifactResource
		if err = r.Scan(&raw); err != nil {
			r.Close()
			return out, err
		}
		if json.Unmarshal([]byte(raw), &item) != nil {
			r.Close()
			return out, artifactError("snapshot_corrupt", "The retained resource catalog entry is invalid.")
		}
		out.Resources = append(out.Resources, item)
	}
	if err = r.Err(); err != nil {
		r.Close()
		return out, err
	}
	r.Close()
	opens, err := tx.Query(ctx, `SELECT receipt_json FROM run_artifact_catalog_open_receipts WHERE snapshot_id=? ORDER BY ordinal`, string(snapshotID))
	if err != nil {
		return out, err
	}
	for opens.Next() {
		var raw string
		var item seam.RunArtifactsOpenReceipt
		if err = opens.Scan(&raw); err != nil {
			opens.Close()
			return out, err
		}
		if json.Unmarshal([]byte(raw), &item) != nil {
			opens.Close()
			return out, artifactError("snapshot_corrupt", "The retained open receipt is invalid.")
		}
		out.OpenReceipts = append(out.OpenReceipts, item)
	}
	if err = opens.Err(); err != nil {
		opens.Close()
		return out, err
	}
	opens.Close()
	return out, nil
}
