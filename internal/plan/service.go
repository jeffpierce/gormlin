package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Service reads and writes plan facts for conversations.
type Service struct {
	facts Facts
	log   *slog.Logger
	mu    sync.Mutex
}

func New(facts Facts, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{facts: facts, log: log.With("module", "plan")}
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func validText(label, text string, max int) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("%s must not be empty", label)
	}
	if n := utf8.RuneCountInString(text); n > max {
		return "", fmt.Errorf("%s is %d characters; the limit is %d", label, n, max)
	}
	return text, nil
}

func (s *Service) folded(ctx context.Context, conversationID string) ([]Record, bool, error) {
	// Recovery snapshots are self-contained. Bound reads explicitly; never act on a missing plan.
	lines, more, err := s.facts.Read(ctx, conversationID, "plan", 65536)
	if err != nil {
		return nil, false, fmt.Errorf("read plan facts for %s: %w", conversationID, err)
	}
	var out []Record
	index := map[string]int{}
	for _, raw := range lines {
		var line planLine
		if err := json.Unmarshal(raw, &line); err != nil {
			return nil, false, fmt.Errorf("decode plan fact for %s: %w", conversationID, err)
		}
		i, seen := index[line.ToolCallID]
		if !seen {
			index[line.ToolCallID] = len(out)
			out = append(out, Record{ToolCallID: line.ToolCallID, Plan: line.Plan, Steps: []seam.GoalStep{}})
			i = len(out) - 1
		}
		r := &out[i]
		r.Approval = line.Approval
		r.State, r.At = seam.PlanRecordState(line.State), line.At
		if line.Plan != "" {
			r.Plan = line.Plan
		}
		r.EditedPlan, r.Reason = line.EditedPlan, line.Reason
		if line.Objective != "" || line.Steps != nil {
			r.Objective, r.Steps = line.Objective, line.Steps
		}
		r.EditedObjective, r.EditedSteps = line.EditedObjective, line.EditedSteps
		r.GoalID, r.GoalError = line.GoalID, line.GoalError
		r.Replaced = line.Replaced
	}
	if len(out) > MaxPlansShown {
		out, more = out[len(out)-MaxPlansShown:], true
	}
	return out, more, nil
}

// Propose records the plan the agent just submitted. An earlier proposal that
// is still undecided is marked superseded, so at most one stays open.
func (s *Service) Propose(ctx context.Context, conversationID, toolCallID, objective, text string, steps []seam.GoalStep) error {
	text, err := validText("plan", text, MaxPlanChars)
	if err != nil {
		return err
	}
	if objective, err = validObjective(objective); err != nil {
		return err
	}
	if steps, err = ValidSteps(steps, false); err != nil {
		return err
	}
	if conversationID == "" || toolCallID == "" {
		return errors.New("a plan proposal needs a conversation and a tool call identity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	records, _, err := s.folded(ctx, conversationID)
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.ToolCallID == toolCallID {
			return fmt.Errorf("plan %s is already retained; use its existing decision", toolCallID)
		}
		if r.Approval != nil && !r.Approval.Complete && !r.Approval.Abandoned {
			return fmt.Errorf("plan %s has unfinished approval effects; resume it before proposing another plan", r.ToolCallID)
		}
		if r.State == StateProposed && r.ToolCallID != toolCallID {
			if err := s.facts.Append(ctx, conversationID, "plan", planLine{ToolCallID: r.ToolCallID, State: StateSuperseded, At: now()}); err != nil {
				return err
			}
			s.log.Info("plan superseded", "conversation_id", conversationID, "tool_call_id", r.ToolCallID, "by", toolCallID)
		}
	}
	if err := s.facts.Append(ctx, conversationID, "plan", planLine{ToolCallID: toolCallID, State: StateProposed, Plan: text, At: now(), Objective: objective, Steps: steps}); err != nil {
		return err
	}
	s.log.Info("plan proposed", "conversation_id", conversationID, "tool_call_id", toolCallID, "chars", utf8.RuneCountInString(text), "steps", len(steps))
	return nil
}

// RecordReturnTier remembers the explicit tier the conversation is leaving for
// Plan ("" when it followed the default), so Approve can restore it.
func (s *Service) RecordReturnTier(ctx context.Context, conversationID, tier string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.facts.Append(ctx, conversationID, "plan_return", returnLine{Tier: tier}); err != nil {
		return err
	}
	s.log.Info("plan return tier recorded", "conversation_id", conversationID, "tier", tier)
	return nil
}

func (s *Service) returnTier(ctx context.Context, conversationID string) (string, error) {
	lines, _, err := s.facts.Read(ctx, conversationID, "plan_return", 1)
	if err != nil || len(lines) == 0 {
		return "", err
	}
	var line returnLine
	if err := json.Unmarshal(lines[0], &line); err != nil {
		return "", fmt.Errorf("decode plan return tier for %s: %w", conversationID, err)
	}
	return line.Tier, nil
}

// Read returns the conversation's plans and return tier.
func (s *Service) Read(ctx context.Context, conversationID string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	records, more, err := s.folded(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	ret, err := s.returnTier(ctx, conversationID)
	if err != nil {
		return State{}, err
	}
	if records == nil {
		records = []Record{}
	}
	return State{Plans: records, PlansTruncated: more, ReturnTier: ret}, nil
}
