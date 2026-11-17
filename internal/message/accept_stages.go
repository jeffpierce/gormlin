package message

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// acceptSlow is when a send's acceptance is long enough that its stages are
// logged without any debug module: accepting a message is meant to take
// milliseconds, so anything it waited on shows here by name.
const acceptSlow = time.Second

type acceptStagesKey struct{}

// acceptStages times the stages of one send, from Send entry to its return.
type acceptStages struct {
	mu             sync.Mutex
	started, since time.Time
	parts          []string
}

func withAcceptStages(ctx context.Context) (context.Context, *acceptStages) {
	now := time.Now()
	stages := &acceptStages{started: now, since: now}
	return context.WithValue(ctx, acceptStagesKey{}, stages), stages
}

// markAcceptStage closes the stage that ended now. A context without a clock
// (a recovery attempt finishing an earlier send) records nothing. A stage
// that took a measurable time is also reported to a lane running the send.
func markAcceptStage(ctx context.Context, name string) {
	stages, _ := ctx.Value(acceptStagesKey{}).(*acceptStages)
	if stages == nil {
		return
	}
	now := time.Now()
	stages.mu.Lock()
	elapsed := now.Sub(stages.since)
	stages.since = now
	stages.parts = append(stages.parts, fmt.Sprintf("%s=%dms", name, elapsed.Milliseconds()))
	stages.mu.Unlock()
	if elapsed >= 10*time.Millisecond {
		depwait.Record(ctx, "message acceptance: "+name, elapsed)
	}
}

// report logs the stages when the whole send took acceptSlow or longer.
func (s *acceptStages) report(log *slog.Logger, cmd seam.SendCommand, accepted seam.Accepted, err error) {
	if s == nil || log == nil {
		return
	}
	total := time.Since(s.started)
	if total < acceptSlow {
		return
	}
	s.mu.Lock()
	parts := append(append([]string(nil), s.parts...), fmt.Sprintf("after_last_stage=%dms", time.Since(s.since).Milliseconds()))
	s.mu.Unlock()
	cause := ""
	if err != nil {
		cause = typedCauseType(err)
	}
	log.Warn("message: acceptance slow", "module", "message", "conversation_id", cmd.ConversationID, "command_id", cmd.CommandID,
		"operation_id", accepted.OperationID, "state", accepted.State, "cause", cause, "total_ms", total.Milliseconds(),
		"stages", strings.Join(parts, " "), "effect", "the message waited this long before it was accepted or refused")
}
