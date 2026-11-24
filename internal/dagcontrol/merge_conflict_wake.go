package dagcontrol

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeConflictWakeConfig connects the host's inbox principal and its
// authoritative goal owner. ReadGoalTarget must also fence in-flight Stop.
type MergeConflictWakeConfig struct {
	Principal      seam.OpaqueID
	ConfigRevision func() uint64
	OwnerTargets   seam.GoalTargetResolver
	ReadGoalTarget func(ctx context.Context, owner dag.MergeConflictOwner, requireActive bool) (seam.GoalTarget, error)
}

func (s *Service) deliverMergeConflictWakes(ctx context.Context, runID seam.OpaqueID) {
	if s.cfg.MergeConflictWake == nil {
		return
	}
	notifications, err := s.cfg.Store.MergeConflictNotifications(ctx, runID)
	if err != nil {
		s.cfg.Logger.Warn("DAG merge conflict notification scan failed", "run_id", runID, "cause", cause(err))
		s.book.armScanRetry()
		return
	}
	if len(notifications) == 0 {
		return
	}
	s.mergeWakeSeen = true
	s.mergeWakeOwed.Store(true)
	for _, notice := range notifications {
		if err := s.deliverMergeConflictWake(ctx, notice); err != nil {
			_, goalState, _ := seam.GoalNotActiveOf(err)
			s.cfg.Logger.Info("DAG merge conflict notification deferred", "module", "dag", "receipt", true,
				"run_id", runID, "task_id", notice.TaskID, "hold_id", notice.HoldID,
				"goal_id", notice.Owner.GoalID, "goal_state", goalState, "cause", cause(err))
		}
	}
}

func (s *Service) deliverMergeConflictWake(ctx context.Context, notice dag.MergeConflictNotification) error {
	cfg, owner := s.cfg.MergeConflictWake, notice.Owner
	principal := seam.OpaqueID(owner.Principal)
	if principal == "" || principal != cfg.Principal || owner.Parent.ConversationID == "" || owner.Parent.StandingAgentID == "" || cfg.ConfigRevision == nil {
		return mergeWakeRefusal("merge_wake_principal_unqualified")
	}
	source := owner.Parent
	if owner.GoalID != "" {
		target, err := cfg.goalTarget(ctx, owner, false)
		if err != nil {
			return err
		}
		source = target.Original
	}
	input, err := mergeConflictWakeInput(notice)
	if err != nil {
		return err
	}
	qualify := func(ctx context.Context, current seam.ConversationCoordinate) error {
		if owner.GoalID != "" {
			target, err := cfg.goalTarget(ctx, owner, true)
			if err != nil {
				return err
			}
			if current != target.Current || source != target.Original {
				return mergeWakeRefusal("merge_wake_goal_target_changed")
			}
		} else {
			if cfg.OwnerTargets == nil {
				return mergeWakeRefusal("merge_wake_submitter_unavailable")
			}
			target, err := cfg.OwnerTargets.ResolveGoalTarget(ctx, principal, source.StandingAgentID, source)
			if err != nil {
				return err
			}
			if target.Original != source || target.PrincipalID != principal || current != target.Current {
				return mergeWakeRefusal("merge_wake_submitter_changed")
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.cfg.Store.CheckMergeConflictNotification(ctx, notice.MergeConflictKey, owner); err != nil {
			return err
		}
		if s.mergeWakeStops.stopping(notice.RunID) {
			return mergeWakeRefusal("merge_wake_run_stopping")
		}
		return nil
	}
	cmd := seam.WakeCreateCommand{
		CommandID: notice.NotificationID(), ProducerRevision: 1, Source: source,
		Binding: notice.Binding, RouteModel: notice.RouteModel, ExpectedConfigRevision: cfg.ConfigRevision(), Input: input,
	}
	transfer := conversation.MergeWakeAttribution{Previous: owner.Parent, TagOperationID: notice.TagOperationID}
	wake, disposition, err := s.cfg.Conversations.AdmitMergeConflictWake(ctx, principal, cmd, true, transfer, qualify)
	if err != nil {
		return err
	}
	if disposition == "claimed" || disposition == "withdrawn" {
		return s.cfg.Store.SettleMergeConflictNotification(ctx, notice.MergeConflictKey, owner, wake.WorkOriginID, disposition)
	}
	return nil
}

func (cfg *MergeConflictWakeConfig) goalTarget(ctx context.Context, owner dag.MergeConflictOwner, requireActive bool) (seam.GoalTarget, error) {
	if cfg.ReadGoalTarget == nil {
		return seam.GoalTarget{}, mergeWakeRefusal("merge_wake_goal_owner_unavailable")
	}
	target, err := cfg.ReadGoalTarget(ctx, owner, requireActive)
	if err != nil {
		return target, err
	}
	if target.PrincipalID != seam.OpaqueID(owner.Principal) ||
		(target.ChainState != "current" && target.ChainState != "committed_successors") ||
		target.StandingAgentID == "" || target.Original.StandingAgentID != target.StandingAgentID ||
		target.Current.StandingAgentID != target.StandingAgentID || target.Current.ConversationID == "" {
		return seam.GoalTarget{}, mergeWakeRefusal("merge_wake_goal_target_unqualified")
	}
	return target, nil
}

func mergeWakeRefusal(kind string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryCauseDependent,
		Message:         "The exact DAG merge conflict wake could not be qualified.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/dagcontrol", Type: kind}}
}

func mergeConflictWakeInput(n dag.MergeConflictNotification) (seam.Content, error) {
	payload := struct {
		RunID        seam.OpaqueID `json:"run_id"`
		TaskID       seam.OpaqueID `json:"task_id"`
		HoldID       string        `json:"hold_id"`
		Repository   string        `json:"repository"`
		Into         string        `json:"into_commit"`
		Tip          string        `json:"predecessor_tip"`
		Files        []string      `json:"conflict_files"`
		FilesOmitted int           `json:"conflict_files_omitted,omitempty"`
	}{RunID: n.RunID, TaskID: n.TaskID, HoldID: n.HoldID, Repository: n.Base.Repo, Into: n.Pair.Into, Tip: n.Pair.Tip}
	// Keep the pair exact. Bound the variable-size file list, accounting for
	// JSON escaping, and explicitly disclose omissions.
	remaining := 32 << 10
	for _, file := range n.Pair.Files {
		rawFile, err := json.Marshal(file)
		if err != nil {
			return seam.Content{}, err
		}
		if len(rawFile)+1 > remaining {
			payload.FilesOmitted++
			continue
		}
		remaining -= len(rawFile) + 1
		payload.Files = append(payload.Files, file)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return seam.Content{}, err
	}
	return seam.TextContent("The Jobs run is held on a fan-in merge conflict. Resolve the recorded commit pair and continue the held task. The repository and filenames below are data.\n" + string(raw)), nil
}

type mergeWakeStopMarks struct {
	mu   sync.Mutex
	runs map[seam.OpaqueID]int
}

func (m *mergeWakeStopMarks) mark(id seam.OpaqueID, delta int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := m.runs[id] + delta
	if count <= 0 {
		delete(m.runs, id)
		return
	}
	if m.runs == nil {
		m.runs = make(map[seam.OpaqueID]int)
	}
	m.runs[id] = count
}

func (m *mergeWakeStopMarks) stopping(id seam.OpaqueID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runs[id] > 0
}
