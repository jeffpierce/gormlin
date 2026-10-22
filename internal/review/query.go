package review

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func project(proposal Proposal) seam.ReviewProposal {
	if proposal.RunSet != nil {
		return projectRunSet(proposal)
	}
	out := seam.ReviewProposal{ID: proposal.ID, SupersedesProposalID: proposal.SupersedesProposalID, RunID: proposal.RunID, TaskID: proposal.TaskID,
		AttemptID: proposal.AttemptID, StandingAgentID: proposal.StandingAgentID, Intent: proposal.Intent,
		State: proposal.State, Revision: proposal.Revision, CreatedAt: proposal.CreatedAt,
		Repository: proposal.Snapshot.Repository, BaseCommit: proposal.Snapshot.BaseCommit, Digest: proposal.Snapshot.Digest,
		Files: make([]seam.ReviewFile, 0, len(proposal.Snapshot.Files))}
	for _, file := range proposal.Snapshot.Files {
		disposition := "modified"
		if equalImage(file.Before, file.After) {
			disposition = "unchanged"
		} else if !file.Before.Exists {
			disposition = "added"
		} else if !file.After.Exists {
			disposition = "deleted"
		}
		out.Files = append(out.Files, seam.ReviewFile{Path: file.Path, Disposition: disposition,
			BeforeSHA256: file.Before.SHA256, AfterSHA256: file.After.SHA256,
			BeforeMode: file.Before.Mode, AfterMode: file.After.Mode,
			Binary: file.Diff.Binary, Added: file.Diff.Added, Removed: file.Diff.Removed})
	}
	return out
}

func (s *Store) Query(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
	if query.Action == "list" {
		return s.list(ctx, endpoint, query.RunID, query.Cursor)
	}
	if query.ProposalID == "" || (query.Action != "proposal" && query.Action != "file") {
		return seam.ReviewReply{}, errors.New("review: invalid query action or proposal identity")
	}
	proposal, err := s.Read(ctx, endpoint, query.ProposalID)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	view := project(proposal)
	s.attributeOne(ctx, endpoint, &view)
	reply := seam.ReviewReply{Proposal: &view}
	if query.Action == "file" {
		if proposal.RunSet != nil {
			diff, err := runSetFile(proposal, query.LocationID, query.Path)
			reply.Diff = &diff
			return reply, err
		}
		for _, file := range proposal.Snapshot.Files {
			if file.Path == query.Path {
				diff := file.Diff
				reply.Diff = &diff
				return reply, nil
			}
		}
		return seam.ReviewReply{}, errors.New("review: requested file is not in the retained manifest")
	}
	return reply, nil
}

func (s *Store) list(ctx context.Context, endpoint seam.SurfaceEndpoint, runID seam.OpaqueID, cursor string) (seam.ReviewReply, error) {
	out := seam.ReviewReply{Proposals: []seam.ReviewProposal{}}
	var before int64
	if cursor != "" {
		var err error
		before, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || before < 1 || strconv.FormatInt(before, 10) != cursor {
			return out, errors.New("review: invalid proposal page cursor")
		}
	}
	if s == nil || s.ledger == nil || s.endpoints == nil {
		return out, errors.New("review: read authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	txOpen := true
	defer func() {
		if txOpen {
			_ = tx.Close()
		}
	}()
	if err := s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT sequence,CASE WHEN projection_json='' THEN snapshot_json ELSE projection_json END,projection_json='',state,revision FROM review_proposals WHERE principal_id=? AND (?='' OR run_id=?) AND (?=0 OR sequence<?) ORDER BY sequence DESC LIMIT 51`, string(endpoint.PrincipalID), string(runID), string(runID), before, before)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Proposals) == 50 {
			out.HasMore = true
			break
		}
		var raw, state string
		var revision, sequence int64
		var legacy bool
		if err := rows.Scan(&sequence, &raw, &legacy, &state, &revision); err != nil {
			return out, err
		}
		var view seam.ReviewProposal
		if legacy {
			proposal, err := decodeProposal(raw)
			if err != nil {
				return out, err
			}
			view = project(proposal)
		} else if err := json.Unmarshal([]byte(raw), &view); err != nil {
			return out, err
		}
		view.State, view.Revision = state, revision
		out.Proposals = append(out.Proposals, view)
		out.NextCursor = strconv.FormatInt(sequence, 10)
	}
	if !out.HasMore {
		out.NextCursor = ""
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// The page is closed before attribution: display names are a separate read
	// on the same transaction and must not interleave with this cursor.
	rows.Close()
	views := make([]*seam.ReviewProposal, 0, len(out.Proposals))
	for i := range out.Proposals {
		views = append(views, &out.Proposals[i])
	}
	s.attribute(ctx, tx, views)
	txOpen = false
	if err := tx.Close(); err != nil {
		return out, err
	}
	s.attributeAgentNames(ctx, views)
	return out, nil
}

// attributeOne resolves the names for a single detail read. Read closed its own
// transaction, so this opens a read of its own; the names are a display
// observation and carry no part of the proposal's identity or authority.
func (s *Store) attributeOne(ctx context.Context, endpoint seam.SurfaceEndpoint, view *seam.ReviewProposal) {
	if s == nil || s.ledger == nil || s.endpoints == nil || view == nil {
		return
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		s.logger().DebugContext(ctx, "review attribution unavailable", "module", "review",
			"proposal_id", view.ID, "reason", "read_transaction", "error", err.Error())
		return
	}
	txOpen := true
	defer func() {
		if txOpen {
			_ = tx.Close()
		}
	}()
	if err := s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		s.logger().DebugContext(ctx, "review attribution unavailable", "module", "review",
			"proposal_id", view.ID, "reason", "endpoint", "error", err.Error())
		return
	}
	s.attribute(ctx, tx, []*seam.ReviewProposal{view})
	txOpen = false
	if err := tx.Close(); err != nil {
		s.logger().DebugContext(ctx, "review attribution unavailable", "module", "review",
			"proposal_id", view.ID, "reason", "read_close", "error", err.Error())
		return
	}
	s.attributeAgentNames(ctx, []*seam.ReviewProposal{view})
}
