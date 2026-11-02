package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	// perWindow notices per window keeps a looping agent from burying the
	// operator's toast tray; the refusal tells the agent when to try again.
	perWindow = 5
	window    = time.Minute
	// retained is how many agent notices stay in the Alerts list at once; the
	// oldest is retired when a new one arrives past it.
	retained = 50
)

// Alerts is the alerts store as this tool sees it.
type Alerts interface {
	Record(seam.AlertEvent)
	Retire(eventID string)
}

type Config struct {
	Lifetime context.Context
	Alerts   Alerts
	Log      *slog.Logger
	Now      func() time.Time
}

type request struct {
	Title   string `json:"title"`
	Message string `json:"message"`
}

type limiter struct {
	mu    sync.Mutex
	sent  []time.Time
	items []string
}

// admit records one send at now, or reports how long until the next is allowed.
func (l *limiter) admit(now time.Time, id string) (retire string, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.sent[:0]
	for _, at := range l.sent {
		if now.Sub(at) < window {
			kept = append(kept, at)
		}
	}
	l.sent = kept
	if len(l.sent) >= perWindow {
		return "", window - now.Sub(l.sent[0])
	}
	l.sent = append(l.sent, now)
	l.items = append(l.items, id)
	if len(l.items) > retained {
		retire, l.items = l.items[0], l.items[1:]
	}
	return retire, 0
}

// Handler records the notice as an alert event; the alerts deliveries then
// honour the operator's per-channel preferences for it.
func Handler(cfg Config) tools.RichHandler {
	lim := &limiter{}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Alerts == nil {
			return errorResult("Notifications are unavailable."), nil
		}
		var p request
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return errorResult(`notify takes {"title": "<headline>", "message": "<what the operator needs to know>"}.`), nil
		}
		p.Title, p.Message = strings.TrimSpace(p.Title), strings.TrimSpace(p.Message)
		if p.Title == "" || p.Message == "" {
			return errorResult("notify needs a non-empty title and message."), nil
		}
		if n := utf8.RuneCountInString(p.Title); n > maxTitleRunes {
			return errorResult(fmt.Sprintf("title is %d characters; the limit is %d.", n, maxTitleRunes)), nil
		}
		if n := utf8.RuneCountInString(p.Message); n > maxMessageRunes {
			return errorResult(fmt.Sprintf("message is %d characters; the limit is %d.", n, maxMessageRunes)), nil
		}
		exec := tools.ExecutionContextFrom(ctx)
		id := "agent-notify:" + string(seam.NewOpaqueID())
		now := cfg.Now()
		retire, wait := lim.admit(now, id)
		if wait > 0 {
			cfg.Log.Warn("agent notice refused", "module", "alerts", "receipt", true, "operation_id", exec.OperationID,
				"tool_call_id", exec.ToolCallID, "agent", exec.StandingAgentID, "retry_after_s", int(wait.Seconds())+1)
			return errorResult(fmt.Sprintf("Not sent: %d notices in the last minute is the limit. Try again in %d seconds.", perWindow, int(wait.Seconds())+1)), nil
		}
		if retire != "" {
			cfg.Alerts.Retire(retire)
		}
		event := seam.AlertEvent{ID: id, EventKind: seam.AlertAgentNotify, Source: "agent:" + string(exec.StandingAgentID),
			Title: p.Title, Reason: p.Message, OperationID: string(exec.OperationID), ObservedAt: now.UTC().Format(time.RFC3339Nano)}
		if exec.AcceptedOrigin != nil {
			event.ConversationID = string(exec.AcceptedOrigin.ConversationID)
		}
		cfg.Alerts.Record(event)
		cfg.Log.Info("agent notice recorded", "module", "alerts", "receipt", true, "event_id", id, "operation_id", exec.OperationID,
			"tool_call_id", exec.ToolCallID, "agent", exec.StandingAgentID, "title_len", len(p.Title), "message_len", len(p.Message))
		return tools.JSONResult(map[string]any{"sent": true, "event_id": id})
	}
}

func errorResult(message string) tools.ToolResult {
	result := tools.TextResult(message)
	result.IsError = true
	return result
}
