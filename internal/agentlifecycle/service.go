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

// Service retires through Entries. Turns and Jobs only name the work still
// running in the retire receipt; a missing or failing reader never blocks a
// retire (gormlin:154 S4-26: retire is an archive that restore reverses).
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
			outcome = "change_unconfirmed"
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

// RetireStandingAgent refuses Prime, then archives the agent's entries. Work
// the agent still has running does not block it: the retire acts first, then
// the receipt names that work (WARN) so it can be finished or cancelled.
func (s *Service) RetireStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	if id == seam.StandingAgentID {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, refuse(seam.CodeAgentProtected, "prime_cannot_be_retired", "Prime ("+string(id)+") cannot be retired."))
	}
	out, err := s.Entries.ArchiveStandingAgent(stamped(ctx, "retire"), id)
	if err != nil {
		return seam.StandingAgentRetirement{}, s.refused("retire", id, err)
	}
	running, unread := s.runningWork(ctx, id)
	args := []any{"module", "agents", "receipt", true, "standing_agent_id", id, "outcome", "retired",
		"agent_def_entry", out.AgentDefEntry, "entries_archived", out.Entries, "running_work", running, "activity_unread", unread}
	if running != "" {
		s.Log.Warn("agent retired with work still running", append(args, "effect", "that work keeps running until it finishes or is cancelled; restore returns the agent to the roster")...)
	} else {
		s.Log.Info("agent retired", args...)
	}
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

// runningWork names the agent's running turns and jobs for the retire receipt
// ("" when none were seen). unread says which activity could not be read or
// was partial; that is logged, never a refusal.
func (s *Service) runningWork(ctx context.Context, id seam.OpaqueID) (string, string) {
	var parts, unread []string
	var work seam.AgentActivitySnapshot
	if s.Turns == nil {
		unread = append(unread, "turns: no reader")
	} else if w, err := s.Turns.ReadAgentWork(ctx, id); err != nil {
		unread = append(unread, "turns: "+err.Error())
	} else {
		work = w
		if !w.Available || w.Closing || w.Truncated {
			unread = append(unread, fmt.Sprintf("turns: available=%t closing=%t truncated=%t", w.Available, w.Closing, w.Truncated))
		}
	}
	var jobs seam.CommandJobActivitySnapshot
	if s.Jobs == nil {
		unread = append(unread, "jobs: no reader")
	} else if j, err := s.Jobs.ReadActiveCommandJobs(ctx); err != nil {
		unread = append(unread, "jobs: "+err.Error())
	} else {
		jobs = j
		if !j.Available || j.Closing || j.Truncated {
			unread = append(unread, fmt.Sprintf("jobs: available=%t closing=%t truncated=%t", j.Available, j.Closing, j.Truncated))
		}
	}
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
	return strings.Join(parts, " and "), strings.Join(unread, "; ")
}
