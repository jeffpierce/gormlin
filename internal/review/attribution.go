package review

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AgentNameReader is configuration's own projection of standing-agent display
// names. Review does not store, cache or invent a name: it asks the authority
// that owns the definition, at read time, for the ids its retained proposals
// name. A missing reader or a missing pinned definition leaves the name absent.
type AgentNameReader interface {
	ReadDAGAgents(context.Context, []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error)
}

// UseAgentNames attaches the configuration projection used to resolve standing
// agent display names. It is additive: without it the projection still carries
// every id and the retained task title, and the surface shows the exact id.
func (s *Store) UseAgentNames(reader AgentNameReader) *Store {
	if s != nil {
		s.agentNames = reader
	}
	return s
}

// attribute fills task titles while the proposal read transaction is open.
// Agent names are resolved after it closes so Palace never runs under it.
func (s *Store) attribute(ctx context.Context, tx *ledger.ReadTx, views []*seam.ReviewProposal) {
	if s == nil || tx == nil || len(views) == 0 {
		return
	}
	titled, titleErrors := 0, 0
	for _, view := range views {
		if view == nil || view.TaskID == "" {
			continue
		}
		title, err := taskTitle(ctx, tx, view.RunID, view.TaskID)
		if err != nil {
			titleErrors++
			continue
		}
		if title != "" {
			view.TaskTitle = title
			titled++
		}
	}
	s.logger().DebugContext(ctx, "review attribution resolved", "module", "review",
		"proposals", len(views), "task_titles", titled, "task_title_unreadable", titleErrors,
		"agent_name_reader", s.agentNames != nil)
}

// Agent names may require Palace I/O, so this runs only after the review
// caller closes its ledger read transaction.
func (s *Store) attributeAgentNames(ctx context.Context, views []*seam.ReviewProposal) {
	named, err := s.agentNamesFor(ctx, views)
	s.logger().DebugContext(ctx, "review agent names resolved", "module", "review",
		"proposals", len(views), "agent_names", named, "agent_name_error", errorCause(err))
}

// agentNamesFor asks configuration for current display names at an exact
// configuration revision. A missing name stays empty; the ID remains visible.
// The reader's bound limits each batch without dropping names.
func (s *Store) agentNamesFor(ctx context.Context, views []*seam.ReviewProposal) (int, error) {
	if s.agentNames == nil {
		return 0, nil
	}
	pending := make([]seam.OpaqueID, 0, len(views))
	seen := make(map[seam.OpaqueID]bool, len(views))
	for _, view := range views {
		if view == nil || view.StandingAgentID == "" || seen[view.StandingAgentID] {
			continue
		}
		seen[view.StandingAgentID] = true
		pending = append(pending, view.StandingAgentID)
	}
	names := make(map[seam.OpaqueID]string, len(pending))
	for len(pending) > 0 {
		batch := pending
		if len(batch) > agentNameBatch {
			batch = batch[:agentNameBatch]
		}
		pending = pending[len(batch):]
		_, rows, err := s.agentNames.ReadDAGAgents(ctx, batch)
		if err != nil {
			return len(names), err
		}
		for _, row := range rows {
			if row.DisplayName != "" {
				names[row.StandingAgentID] = row.DisplayName
			}
		}
	}
	for _, view := range views {
		if view != nil {
			view.AgentDisplayName = names[view.StandingAgentID]
		}
	}
	return len(names), nil
}

// agentNameBatch matches the configuration projection's own accepted bound.
const agentNameBatch = 33

// taskTitle reads the title from the DAG task's retained spec. The spec is the
// same authority the run projection titles a lane from; review reads it rather
// than keeping a second copy that could disagree. A task that no longer exists
// yields no title and no error, because an absent name is not a read failure.
func taskTitle(ctx context.Context, tx *ledger.ReadTx, runID, taskID seam.OpaqueID) (string, error) {
	var title sql.NullString
	err := tx.QueryRow(ctx, `SELECT json_extract(spec_json,'$.title') FROM dag_tasks WHERE task_id=? AND run_id=?`,
		string(taskID), string(runID)).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return title.String, nil
}

// logger keeps diagnostics available for a store built without a logger; an
// attribution read must not fail because nothing was configured to observe it.
func (s *Store) logger() *slog.Logger {
	if s == nil || s.log == nil {
		return slog.Default()
	}
	return s.log
}

func errorCause(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
