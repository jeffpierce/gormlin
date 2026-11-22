package mcpclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// logOffers is the one INFO line per session saying what the server offers
// besides tools: capability names, counts and the instructions' size. Never
// the text.
func (s *runtimeSession) logOffers() {
	o := s.offers
	o.mu.Lock()
	defer o.mu.Unlock()
	args := []any{"module", "mcp.client", "receipt", true, "server", s.serverName, "generation", s.generation,
		"config_revision", s.configRevision, "instructions", o.instructions != "", "instructions_bytes", len(o.instructions),
		"prompts", o.prompts != nil, "resources", o.resources != nil}
	if o.prompts != nil {
		args = append(args, "prompt_count", len(o.promptList), "prompts_list_changed", o.prompts.ListChanged, "prompts_stale_cause", o.promptCause)
	}
	if o.resources != nil {
		// resources_subscribed counts the subscriptions the server acknowledged
		// on this generation (heartbeat triggers ask for them after this line,
		// so at connect it is 0). A read always asks the server again.
		args = append(args, "resource_count", len(o.resourceList), "resource_template_count", len(o.templateList),
			"resources_list_changed", o.resources.ListChanged, "resources_subscribe_offered", o.resources.Subscribe,
			"resources_subscribed", s.subs.listening(), "resources_stale_cause", o.resourceCause)
	}
	s.requests.log.Info("mcp client server offers", args...)
}

// contentReceipt is the INFO line each read of a server's instructions,
// prompts or resources ends with: who read what (a prompt's name, or a
// resource uri's scheme and a short hash, since a uri can carry private
// data), the position and size of what was served, and how it ended. Never
// the text.
type contentReceipt struct {
	s         *runtimeSession
	server    string
	action    string
	item      []any
	execution tools.ExecutionContext
	started   time.Time
	log       func(msg string, args ...any)
}

func newContentReceipt(ctx context.Context, m *Manager, server, action string, item ...any) *contentReceipt {
	return &contentReceipt{server: server, action: action, item: item, execution: tools.ExecutionContextFrom(ctx),
		started: time.Now(), log: m.log.Info}
}

func (rc *contentReceipt) finish(outcome, cause string, extra ...any) {
	args := []any{"module", "mcp.client", "receipt", true, "server", rc.server}
	if rc.s != nil {
		args = append(args, "generation", rc.s.generation, "config_revision", rc.s.configRevision)
	}
	args = append(args, "action", rc.action)
	args = append(args, rc.item...)
	if rc.execution.OperationID != "" {
		args = append(args, "operation_id", rc.execution.OperationID, "tool_call_id", rc.execution.ToolCallID)
	}
	args = append(args, "elapsed_ms", time.Since(rc.started).Milliseconds(), "outcome", outcome)
	if cause != "" {
		args = append(args, "cause", cause)
	}
	rc.log("mcp client server content read", append(args, extra...)...)
}

// uriFields names a resource uri in a log line by its scheme and a short hash.
func uriFields(uri string) []any {
	scheme := "none"
	if parsed, err := url.Parse(uri); err == nil && parsed.Scheme != "" {
		scheme = strings.ToLower(parsed.Scheme)
	}
	if len(scheme) > 32 || strings.ContainsFunc(scheme, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.')
	}) {
		scheme = "unreadable"
	}
	sum := sha256.Sum256([]byte(uri))
	return []any{"uri_scheme", scheme, "uri_hash", hex.EncodeToString(sum[:6])}
}
