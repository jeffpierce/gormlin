package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Control includes exact-ID reads so mutations never depend on list page size.
type Control interface {
	seam.HeartbeatControl
	Read(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (seam.HeartbeatSchedule, error)
}

type Config struct {
	Lifetime context.Context
	// Control is the same service the Admin schedule editor reaches through the bridge.
	Control  Control
	Endpoint seam.SurfaceEndpoint
	Log      *slog.Logger
}

type request struct {
	Cursor          string  `json:"cursor"`
	Action          string  `json:"action"`
	ScheduleID      string  `json:"schedule_id"`
	IntervalSeconds *int64  `json:"interval_seconds"`
	Cron            *string `json:"cron"`
	Prompt          *string `json:"prompt"`
	Enabled         *bool   `json:"enabled"`
	// The third timing option (trigger.go).
	TriggerServer        *string `json:"trigger_server"`
	TriggerURI           *string `json:"trigger_uri"`
	TriggerMinGapSeconds *int64  `json:"trigger_min_gap_seconds"`
	TriggerWhileBusy     *string `json:"trigger_while_busy"`
}

const maxListed = 100

// Handler creates, updates and lists the calling agent's own schedules. The
// destination is the agent's own conversation, qualified by the host.
func Handler(cfg Config) tools.RichHandler {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("module", "heartbeat", "tool", ToolName)
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Control == nil {
			return errorResult("Schedules are unavailable."), nil
		}
		var p request
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return errorResult("schedule arguments are invalid: " + err.Error()), nil
		}
		agent := seam.OpaqueID(tools.ExecutionContextFrom(ctx).StandingAgentID)
		var (
			out any
			err error
		)
		switch p.Action {
		case "list":
			out, err = list(ctx, cfg, p.Cursor)
		case "create":
			out, err = create(ctx, cfg, agent, p)
		case "update":
			out, err = update(ctx, cfg, p)
		case "delete":
			out, err = remove(ctx, cfg, p)
		case "pause_all":
			out, err = cfg.Control.PauseAll(ctx, cfg.Endpoint)
		case "resume_all":
			out, err = cfg.Control.ResumeAll(ctx, cfg.Endpoint)
		default:
			err = errors.New(`schedule action must be "list", "create", "update", "delete", "pause_all" or "resume_all"`)
		}
		if err != nil {
			log.Info("schedule tool refused", "receipt", true, "action", p.Action, "schedule_id", p.ScheduleID, "agent_id", agent, "cause", err.Error())
			return errorResult(err.Error()), nil
		}
		log.Info("schedule tool done", "action", p.Action, "schedule_id", p.ScheduleID, "agent_id", agent)
		return tools.JSONResult(out)
	}
}

type view struct {
	ScheduleID seam.OpaqueID `json:"schedule_id"`
	// ConversationID is where each fire is queued: the agent's own Main, not
	// the conversation the schedule was created from.
	ConversationID  seam.OpaqueID `json:"conversation_id"`
	IntervalSeconds int64         `json:"interval_seconds,omitempty"`
	Cron            string        `json:"cron,omitempty"`
	Trigger         *triggerView  `json:"trigger,omitempty"`
	Enabled         bool          `json:"enabled"`
	PausedBy        string        `json:"paused_by,omitempty"`
	// NextDueAt is absent for a trigger schedule no notice has made due.
	NextDueAt      time.Time `json:"next_due_at,omitzero"`
	LastFiredAt    time.Time `json:"last_fired_at,omitzero"`
	LastHoldReason string    `json:"last_hold_reason,omitempty"`
	Prompt         string    `json:"prompt"`
}

func viewOf(s seam.HeartbeatSchedule) view {
	text := ""
	for _, b := range s.Prompt.Blocks {
		text += b.Text
	}
	return view{ScheduleID: s.ScheduleID, ConversationID: s.Destination.ConversationID, IntervalSeconds: s.IntervalSeconds, Cron: s.Cron, Trigger: triggerViewOf(s), Enabled: s.Enabled, PausedBy: string(s.PausedBy),
		NextDueAt: s.NextDueAt.Local(), LastFiredAt: s.LastFiredAt.Local(), LastHoldReason: s.LastHoldReason, Prompt: text}
}

func list(ctx context.Context, cfg Config, cursor string) (any, error) {
	page, err := cfg.Control.List(ctx, cfg.Endpoint, cursor, maxListed)
	if err != nil {
		return nil, err
	}
	out := make([]view, 0, len(page.Schedules))
	for _, s := range page.Schedules {
		out = append(out, viewOf(s))
	}
	return map[string]any{"schedules": out, "truncated": page.HasMore, "next_cursor": page.NextCursor}, nil
}

func create(ctx context.Context, cfg Config, agent seam.OpaqueID, p request) (any, error) {
	if p.Prompt == nil || *p.Prompt == "" {
		return nil, errors.New("create needs a prompt")
	}
	prepared, err := cfg.Control.Prepare(ctx, cfg.Endpoint, agent)
	if err != nil {
		return nil, err
	}
	cmd := seam.HeartbeatScheduleCreate{CommandID: seam.NewOpaqueID(), StandingAgentID: agent, Destination: prepared.Destination,
		ExpectedConfigRevision: prepared.ConfigRevision, Prompt: seam.TextContent(*p.Prompt), FirstDueAt: time.Now()}
	if p.triggerGiven() {
		if cmd.Trigger, err = triggerFrom(p, nil); err != nil {
			return nil, err
		}
	}
	if p.IntervalSeconds != nil {
		cmd.IntervalSeconds = *p.IntervalSeconds
		cmd.FirstDueAt = time.Now().Add(time.Duration(*p.IntervalSeconds) * time.Second)
	}
	if p.Cron != nil {
		cmd.Cron = *p.Cron
	}
	cmd.Enabled = p.Enabled != nil && *p.Enabled
	saved, err := cfg.Control.Create(ctx, cfg.Endpoint, cmd)
	if err != nil {
		return nil, err
	}
	return viewOf(saved), nil
}

func remove(ctx context.Context, cfg Config, p request) (any, error) {
	if p.ScheduleID == "" {
		return nil, errors.New("delete needs schedule_id")
	}
	s, err := cfg.Control.Read(ctx, cfg.Endpoint, seam.OpaqueID(p.ScheduleID))
	if err != nil {
		return nil, err
	}
	if err := cfg.Control.Delete(ctx, cfg.Endpoint, seam.HeartbeatScheduleDelete{CommandID: seam.NewOpaqueID(), ScheduleID: s.ScheduleID, ExpectedRevision: s.Revision}); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": s.ScheduleID}, nil
}

func update(ctx context.Context, cfg Config, p request) (any, error) {
	if p.ScheduleID == "" {
		return nil, errors.New("update needs schedule_id")
	}
	s, err := cfg.Control.Read(ctx, cfg.Endpoint, seam.OpaqueID(p.ScheduleID))
	if err != nil {
		return nil, err
	}
	cmd := seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: s.ScheduleID, ExpectedRevision: s.Revision,
		StandingAgentID: s.StandingAgentID, Destination: s.Destination, Binding: s.Binding, RouteModel: s.RouteModel,
		ExpectedConfigRevision: s.ExpectedConfigRevision, IntervalSeconds: s.IntervalSeconds, Cron: s.Cron, Trigger: s.Trigger, Prompt: s.Prompt, Enabled: s.Enabled}
	if p.triggerGiven() {
		if cmd.Trigger, err = triggerFrom(p, s.Trigger); err != nil {
			return nil, err
		}
		cmd.IntervalSeconds, cmd.Cron = 0, ""
	} else if p.IntervalSeconds != nil || p.Cron != nil {
		// Setting a clock timing replaces a saved trigger, as one clock timing replaces the other.
		cmd.Trigger = nil
	}
	if p.IntervalSeconds != nil {
		cmd.IntervalSeconds = *p.IntervalSeconds
		if p.Cron == nil {
			cmd.Cron = ""
		}
	}
	if p.Cron != nil {
		cmd.Cron = *p.Cron
		if p.IntervalSeconds == nil {
			cmd.IntervalSeconds = 0
		}
	}
	if p.Prompt != nil {
		cmd.Prompt = seam.TextContent(*p.Prompt)
	}
	if p.Enabled != nil {
		cmd.Enabled = *p.Enabled
	}
	saved, err := cfg.Control.Update(ctx, cfg.Endpoint, cmd)
	if err != nil {
		return nil, err
	}
	return viewOf(saved), nil
}

func errorResult(message string) tools.ToolResult {
	result := tools.TextResult(message)
	result.IsError = true
	return result
}
