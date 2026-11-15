// Package agentlifecycle retires and restores standing agents (project lead,
// 2026-11-02: "Approved"). Retiring archives the agent's agent_def, soul, role
// and agent_instructions Palace entries, which takes it off the roster and out
// of the route choices; restoring unarchives them. The Admin bridge route and
// the standing_agent tool both call this one Service.
package agentlifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Entries is the Palace side: the archive flips and the retired listing.
type Entries interface {
	ArchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error)
	UnarchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error)
	ListRetiredStandingAgents(ctx context.Context) ([]seam.RetiredStandingAgent, error)
}

// Service needs all three collaborators: without the activity readers it could
// not prove the agent idle, so a missing one refuses the retire.
type Service struct {
	Entries Entries
	Turns   seam.AgentActivityReader
	Jobs    seam.CommandJobActivityReader
	Log     *slog.Logger
}

var _ seam.StandingAgentLifecycle = (*Service)(nil)

func refuse(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "agentlifecycle", Type: cause}}
}

func (s *Service) receipt(msg string, id seam.OpaqueID, args ...any) {
	s.Log.Info(msg, append([]any{"module", "agents", "receipt", true, "standing_agent_id", id}, args...)...)
}

func (s *Service) refused(op string, id seam.OpaqueID, err error) error {
	cause, outcome := "", "failed"
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause = typed.UnderlyingCause.Type
		if typed.Phase == seam.PhaseCommit || typed.Phase == seam.PhaseReconciliation {
			outcome = "reconciliation_required"
		} else if typed.Phase == seam.PhaseValidation {
			outcome = "refused"
		}
	}
	s.Log.Info("agent."+op+" "+outcome, "module", "agents", "receipt", true, "standing_agent_id", id, "outcome", outcome, "cause", cause, "error", err.Error())
	return err
}

func stamped(ctx context.Context, op string) context.Context {
	return seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: op + "_standing_agent"})
}

// RetireStandingAgent refuses Prime, refuses while the agent has a running
// turn or job (naming them), then archives its entries.
func (s *Service) RetireStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	if id == seam.StandingAgentID {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, refuse(seam.CodeAgentProtected, "prime_cannot_be_retired", "Prime ("+string(id)+") cannot be retired."))
	}
	if busy, err := s.busy(ctx, id); err != nil {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, err)
	} else if busy != "" {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, refuse(seam.CodeAgentBusy, "agent_busy", fmt.Sprintf("%s cannot be retired while it has %s. Let them finish or cancel them, then retire it.", id, busy)))
	}
	out, err := s.Entries.ArchiveStandingAgent(stamped(ctx, "retire"), id)
	if err != nil {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, err)
	}
	s.receipt("agent retired", id, "outcome", "retired", "agent_def_entry", out.AgentDefEntry, "entries_archived", out.Entries)
	return out, nil
}

// RestoreStandingAgent unarchives a retired agent's entries.
func (s *Service) RestoreStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	out, err := s.Entries.UnarchiveStandingAgent(stamped(ctx, "restore"), id)
	if err != nil {
		return seam.StandingAgentRetirement{}, s.refused("restore", id, err)
	}
	s.receipt("agent restored", id, "outcome", "restored", "agent_def_entry", out.AgentDefEntry, "entries_unarchived", out.Entries)
	return out, nil
}

func (s *Service) ListRetiredStandingAgents(ctx context.Context) ([]seam.RetiredStandingAgent, error) {
	return s.Entries.ListRetiredStandingAgents(ctx)
}

// busy describes the agent's running turns and jobs, or "" when it has none.
// It errors when idleness cannot be proven (reader missing, unavailable or
// truncated): an unprovable idle is never treated as idle.
func (s *Service) busy(ctx context.Context, id seam.OpaqueID) (string, error) {
	if s.Turns == nil || s.Jobs == nil {
		return "", refuse(seam.CodeAgentBusy, "activity_reader_missing", "Retiring is unavailable: this host cannot see running turns and jobs.")
	}
	work, err := s.Turns.ReadAgentWork(ctx, id)
	if err != nil {
		return "", refuse(seam.CodeAgentBusy, "turn_activity_unreadable", "Running turns could not be read: "+err.Error())
	}
	if !work.Available || work.Closing || work.Truncated {
		return "", refuse(seam.CodeAgentBusy, "turn_activity_unprovable", "Running turns cannot be proven absent right now (activity unavailable, closing or truncated).")
	}
	jobs, err := s.Jobs.ReadActiveCommandJobs(ctx)
	if err != nil {
		return "", refuse(seam.CodeAgentBusy, "job_activity_unreadable", "Running jobs could not be read: "+err.Error())
	}
	if !jobs.Available || jobs.Closing || jobs.Truncated {
		return "", refuse(seam.CodeAgentBusy, "job_activity_unprovable", "Running jobs cannot be proven absent right now (activity unavailable, closing or truncated).")
	}
	var parts []string
	if len(work.Operations) > 0 {
		var ops []string
		for _, op := range work.Operations {
			ops = append(ops, fmt.Sprintf("%s (%s, conversation %s)", op.OperationID, op.State, op.ConversationID))
		}
		parts = append(parts, fmt.Sprintf("%d running turn(s): %s", len(ops), strings.Join(ops, "; ")))
	}
	var running []string
	for _, job := range jobs.Jobs {
		if job.StandingAgentID == id && !job.ProcessComplete && !job.Shutdown {
			running = append(running, string(job.JobID))
		}
	}
	if len(running) > 0 {
		parts = append(parts, fmt.Sprintf("%d running job(s): %s", len(running), strings.Join(running, ", ")))
	}
	return strings.Join(parts, " and "), nil
}
