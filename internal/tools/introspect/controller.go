package introspect

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	maxTurnsPerRead = 20
	maxReadRunes    = 20000
	anchorMaxRunes  = 140
)

// HistoryReader reads one caller-scoped conversation. Live readers may expose
// the active turn; transcript readers adapt the canonical persisted transcript.
type HistoryReader interface {
	Read(ctx context.Context, conversationID, operationID seam.OpaqueID) ([]Turn, error)
}

type Sources struct{ Live, Transcript HistoryReader }

type Controller struct{ sources Sources }

func NewController(sources Sources) *Controller { return &Controller{sources: sources} }

// Turn preserves only canonical user/assistant content and an observed
// interruption bit. Readers must not synthesize reasoning from provider traces.
type Turn struct {
	Key         string
	Input       seam.Content
	Response    *seam.Content
	Interrupted bool
}

func (c *Controller) Thinking(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if sid := strings.TrimSpace(stringParam(params, "session_id")); sid != "" {
		return nil, fmt.Errorf("session_id is unsupported; introspect.thinking reads only the calling conversation")
	}
	exec := tools.ExecutionContextFrom(ctx)
	if exec.OperationID == "" || exec.ToolCallID == "" || exec.ConversationTarget.ConversationID == "" {
		return nil, fmt.Errorf("accepted caller conversation identity is unavailable")
	}
	mode := strings.ToLower(strings.TrimSpace(stringParam(params, "mode")))
	turns, source, err := c.gather(ctx, exec.ConversationTarget.ConversationID, exec.OperationID)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch mode {
	case "index":
		if stringParam(params, "cursor") != "" {
			return nil, fmt.Errorf("cursor is supported only in thinking read mode")
		}
		return runIndex(turns, source, stringParam(params, "filter")), nil
	case "read":
		return runRead(turns, source, intParams(params, "turns"), stringParam(params, "cursor"), string(exec.ConversationTarget.ConversationID))
	default:
		return nil, fmt.Errorf("mode must be index or read")
	}
}

func (c *Controller) gather(ctx context.Context, id, operationID seam.OpaqueID) ([]Turn, string, error) {
	var liveErr error
	if c.sources.Live != nil {
		turns, err := c.sources.Live.Read(ctx, id, operationID)
		if err != nil {
			liveErr = fmt.Errorf("read live caller history: %w", err)
		}
		if len(turns) > 0 {
			return turns, "live", nil
		}
	}
	if c.sources.Transcript != nil {
		turns, err := c.sources.Transcript.Read(ctx, id, operationID)
		if err != nil {
			return nil, "", fmt.Errorf("read caller transcript: %w", err)
		}
		if len(turns) > 0 {
			return turns, "transcript", nil
		}
	}
	if liveErr != nil {
		return nil, "", liveErr
	}
	return nil, "none", nil
}

func stringParam(m map[string]interface{}, key string) string { v, _ := m[key].(string); return v }
func intParams(m map[string]interface{}, key string) []int {
	values, _ := m[key].([]interface{})
	out := make([]int, 0, len(values))
	for _, value := range values {
		switch n := value.(type) {
		case int:
			out = append(out, n)
		case int64:
			out = append(out, int(n))
		case float64:
			if n == float64(int(n)) {
				out = append(out, int(n))
			}
		}
	}
	return out
}
