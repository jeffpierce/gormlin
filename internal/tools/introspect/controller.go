package introspect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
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

type thinkingSelection struct {
	turns               []int
	before, width, skip int
}

type thinkingWindow struct {
	turns                           map[int]Turn
	total, activeStart, activeCount int
	fingerprint                     string
	liveDigest                      string
}

type thinkingWindowReader interface {
	readWindow(ctx context.Context, id, operation seam.OpaqueID, selection thinkingSelection) (thinkingWindow, error)
}

func (w thinkingWindow) ordered() []Turn {
	keys := make([]int, 0, len(w.turns))
	for n := range w.turns {
		keys = append(keys, n)
	}
	sort.Ints(keys)
	out := make([]Turn, 0, len(keys))
	for _, n := range keys {
		out = append(out, w.turns[n])
	}
	return out
}

func readThinkingWindow(ctx context.Context, reader HistoryReader, id, operation seam.OpaqueID, q thinkingSelection) (thinkingWindow, error) {
	if reader == nil {
		return thinkingWindow{}, nil
	}
	if paged, ok := reader.(thinkingWindowReader); ok {
		return paged.readWindow(ctx, id, operation, q)
	}
	// Compatibility for supplied in-process readers. The retained and live
	// production readers both implement readWindow.
	turns, err := reader.Read(ctx, id, operation)
	out := thinkingWindow{turns: make(map[int]Turn, len(turns)), total: len(turns)}
	for i, t := range turns {
		out.turns[i+1] = t
	}
	return out, err
}

func (c *Controller) Thinking(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	exec := tools.ExecutionContextFrom(ctx)
	if exec.OperationID == "" || exec.ToolCallID == "" || exec.ConversationTarget.ConversationID == "" {
		return nil, fmt.Errorf("accepted caller conversation identity is unavailable")
	}
	mode := strings.ToLower(strings.TrimSpace(stringParam(params, "mode")))
	token := stringParam(params, "cursor")
	var q thinkingSelection
	var err error
	var readCursor thinkingCursor
	switch mode {
	case "index":
		q.width = maxTurnsPerRead
		if position, ok := strings.CutPrefix(token, "index:"); ok {
			q.before, err = strconv.Atoi(position)
			if err != nil || q.before < 2 {
				return nil, fmt.Errorf("invalid thinking index cursor")
			}
		}
	case "read":
		q.turns, err = selectedThinkingTurns(intParams(params, "turns"))
		if err != nil {
			return nil, err
		}
		if token != "" {
			readCursor, err = parseThinkingCursor(token)
			if err != nil {
				return nil, err
			}
			if readCursor.Turn >= len(q.turns) {
				return nil, fmt.Errorf("invalid thinking cursor position")
			}
			q.skip = readCursor.Turn
		}
	default:
		return nil, fmt.Errorf("mode must be index or read")
	}
	window, source, err := c.gather(ctx, exec.ConversationTarget.ConversationID, exec.OperationID, q)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if mode == "read" {
		digest, err := window.digest(ctx, q.turns)
		if err != nil {
			return nil, err
		}
		if q.skip > 0 && readCursor.Digest != digest && window.fingerprint != "" {
			q.skip = 0
			window, source, err = c.gather(ctx, exec.ConversationTarget.ConversationID, exec.OperationID, q)
			if err != nil {
				return nil, err
			}
			digest, err = window.digest(ctx, q.turns)
			if err != nil {
				return nil, err
			}
		}
		return renderThinkingReadPage(ctx, window.turns, source, q.turns, token, digest)
	}
	return indexThinkingWindow(window, source, stringParam(params, "filter"), q), nil
}

func (w thinkingWindow) digest(ctx context.Context, selected []int) (string, error) {
	scope := string(tools.ExecutionContextFrom(ctx).ConversationTarget.ConversationID)
	if w.fingerprint == "" {
		return thinkingDigest(w.turns, selected, scope)
	}
	data, err := json.Marshal(struct {
		Scope, Fingerprint, Live string
		Turns                    []int
	}{scope, w.fingerprint, w.liveDigest, selected})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func indexThinkingWindow(window thinkingWindow, source, filter string, q thinkingSelection) map[string]interface{} {
	before := q.before
	if before == 0 {
		before = window.total + 1
	}
	start := max(1, before-q.width)
	ordered := make([]Turn, 0, q.width)
	for n := start; n < before && n <= window.total; n++ {
		ordered = append(ordered, window.turns[n])
	}
	result := runIndex(ordered, source, filter)
	entries := result["turns"].([]indexEntry)
	var text strings.Builder
	fmt.Fprintf(&text, "%d matching turn(s) in turns %d to %d of %d - source: %s\n", len(entries), start, min(before-1, window.total), window.total, source)
	for i := range entries {
		entries[i].Turn += start - 1
		e := entries[i]
		fmt.Fprintf(&text, "turn %d Â· %d block(s) Â· %d chars", e.Turn, e.ThinkingBlocks, e.ThinkingChars)
		if e.Interrupted {
			text.WriteString(" Â· INTERRUPTED")
		}
		if e.RedactedBlocks > 0 {
			fmt.Fprintf(&text, " (%d redacted)", e.RedactedBlocks)
		}
		if len(e.Tools) > 0 {
			fmt.Fprintf(&text, " Â· tools: %s", strings.Join(e.Tools, ", "))
		}
		fmt.Fprintf(&text, " Â· %q\n", e.Anchor)
	}
	if start > 1 {
		result["next_cursor"] = "index:" + strconv.Itoa(start)
	}
	text.WriteString("Read reasoning with {\"mode\":\"read\",\"turns\":[...]}.")
	result["total_turns"] = window.total
	result["text"] = text.String()
	return result
}

func (c *Controller) gather(ctx context.Context, id, operation seam.OpaqueID, q thinkingSelection) (thinkingWindow, string, error) {
	live, liveErr := readThinkingWindow(ctx, c.sources.Live, id, operation, q)
	if liveErr == nil && live.total > 0 {
		return live, "live", nil
	}
	durable, err := readThinkingWindow(ctx, c.sources.Transcript, id, operation, q)
	if err != nil {
		return thinkingWindow{}, "", fmt.Errorf("read caller transcript: %w", err)
	}
	if durable.total > 0 {
		return durable, "transcript", nil
	}
	if liveErr != nil {
		return thinkingWindow{}, "", fmt.Errorf("read live caller history: %w", liveErr)
	}
	return thinkingWindow{}, "none", nil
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
