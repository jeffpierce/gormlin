package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type effectiveContinuationTransport struct {
	methods []string
	params  []any
	read    json.RawMessage
	resume  json.RawMessage
	started json.RawMessage
}

func (*effectiveContinuationTransport) Dial(context.Context, []string) error { return nil }
func (t *effectiveContinuationTransport) Do(_ context.Context, method string, params any) (json.RawMessage, error) {
	t.methods = append(t.methods, method)
	t.params = append(t.params, params)
	switch method {
	case "thread/read":
		return t.read, nil
	case methodThreadResume:
		return t.resume, nil
	case methodThreadStart:
		return t.started, nil
	default:
		return json.RawMessage(`{}`), nil
	}
}
func (*effectiveContinuationTransport) Notifications() <-chan InboundMessage { return nil }
func (*effectiveContinuationTransport) Close() error                         { return nil }

func TestRemoteImportUsesNewThreadAndCanonicalHistory(t *testing.T) {
	completed := int64(123)
	read := json.RawMessage(`{"thread":{"id":"old-thread","historyMode":"legacy","status":{"type":"idle"},"turns":[{"id":"newer","status":"completed","completedAt":123}]}}`)
	resume := json.RawMessage(`{"thread":{"id":"old-thread","historyMode":"legacy","status":{"type":"idle"},"turns":[{"id":"newer","status":"completed","completedAt":123}]}}`)
	started := json.RawMessage(`{"thread":{"id":"fresh-thread","historyMode":"legacy","status":{"type":"idle"},"turns":[]}}`)
	for _, tc := range []struct {
		name         string
		read, resume json.RawMessage
		wantMethods  []string
	}{
		{name: "pre-resume mismatch", read: read, wantMethods: []string{"thread/read", "thread/read", methodThreadStart}},
		{name: "post-resume mismatch", read: json.RawMessage(`{"thread":{"id":"old-thread","historyMode":"legacy","status":{"type":"idle"},"turns":[{"id":"recorded-turn","status":"completed","completedAt":123}]}}`), resume: resume, wantMethods: []string{"thread/read", "thread/read", methodThreadResume, methodThreadStart}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &effectiveContinuationTransport{read: tc.read, resume: tc.resume, started: started}
			a := New("binding", transport, nil)
			control := &seam.ContinuationControl{Decision: seam.ContinuationDecision{
				Mode: seam.ContinuationResume, NativeContextCheckpointID: "checkpoint-1",
				Session: &seam.ProviderSession{ProviderSessionID: "old-thread", ProviderTurnID: "recorded-turn"},
			}}
			control.Authorize = func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
				if remote.Failure == "" && remote.ThreadID == "old-thread" && remote.TurnID == "recorded-turn" && remote.TurnStatus == "completed" && remote.TurnCompletedAt != nil && *remote.TurnCompletedAt == completed {
					return control.Decision, nil
				}
				return seam.ContinuationDecision{Mode: seam.ContinuationImport, Reason: "remote_tip_mismatch_import"}, nil
			}
			req := seam.DispatchRequest{PermissionTier: testFullTier, Continuation: control, Binding: seam.BindingCoordinate{VendorModelID: "model"},
				HostTools: &seam.HostToolControl{Definitions: []seam.ToolDefinition{{Name: "accepted_tool", Description: "accepted", InputSchema: json.RawMessage(`{"type":"object"}`)},
					{Name: "computer_use", Description: "accepted desktop authority", InputSchema: json.RawMessage(`{"type":"object"}`)}},
					Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) { return seam.ToolResult{}, nil }}}
			hostMCP := &hostMCPOperation{control: req.HostTools, host: newHostDispatch(context.Background(), req, nil, hostTestLogger()), log: hostTestLogger()}
			defer hostMCP.host.close()
			defer hostMCP.release()
			session, failure, err := a.prepareSession(context.Background(), req, hostMCP)
			if err != nil || failure != nil || session == nil || session.ProviderSessionID != "fresh-thread" {
				t.Fatalf("session=%#v failure=%#v err=%v", session, failure, err)
			}
			if control.Decision.Mode != seam.ContinuationImport || control.Decision.NativeContextCheckpointID != "" {
				t.Fatalf("effective decision=%#v", control.Decision)
			}
			if len(transport.methods) != len(tc.wantMethods) {
				t.Fatalf("methods=%v want %v", transport.methods, tc.wantMethods)
			}
			for i := range tc.wantMethods {
				if transport.methods[i] != tc.wantMethods[i] {
					t.Fatalf("methods=%v want %v", transport.methods, tc.wantMethods)
				}
			}
			for i, method := range transport.methods {
				params, ok := transport.params[i].(map[string]any)
				if !ok {
					continue
				}
				if method == methodThreadStart || method == methodThreadResume || method == methodThreadSettingsUpdate {
					instructions := params["developerInstructions"]
					if method == methodThreadSettingsUpdate {
						if collaboration, valid := params["collaborationMode"].(map[string]any); valid {
							if settings, valid := collaboration["settings"].(map[string]any); valid {
								instructions = settings["developer_instructions"]
							}
						}
					}
					text, valid := instructions.(string)
					if !valid || !strings.Contains(text, "Codex Code Mode JavaScript may inspect ALL_TOOLS") || !strings.Contains(text, "Other user restrictions on tools and effects remain binding.") {
						t.Fatalf("native host-tool clarification missing from %s instructions", method)
					}
				}
				if method == methodThreadResume {
					if _, present := params["dynamicTools"]; present {
						t.Fatalf("unsupported dynamicTools sent on resume: %#v", params)
					}
				}
				if method == methodThreadStart {
					if _, present := params["dynamicTools"]; present {
						t.Fatalf("fresh thread still advertises the image-flattening dynamic transport: %#v", params["dynamicTools"])
					}
					config, ok := params["config"].(map[string]any)
					servers, serverOK := config["mcp_servers"].(map[string]any)
					server, configOK := servers[hostMCPServerName].(map[string]any)
					if !ok || !serverOK || !configOK || !hostMCPThreadConfigMatches(server, server["url"].(string)) {
						t.Fatalf("fresh thread did not receive scoped MCP config: %#v", params["config"])
					}
				}
				if method == methodThreadResume {
					config, ok := params["config"].(map[string]any)
					servers, serverOK := config["mcp_servers"].(map[string]any)
					server, configOK := servers[hostMCPServerName].(map[string]any)
					if !ok || !serverOK || !configOK || !hostMCPThreadConfigMatches(server, server["url"].(string)) {
						t.Fatalf("resume did not receive operation-scoped MCP config: %#v", params["config"])
					}
				}
			}
			history := seam.Transcript{Entries: []seam.TranscriptEntry{{MessageID: "prior", Input: seam.TextContent("canonical prior user"), Response: contentPtr(seam.TextContent("canonical prior answer"))}}}
			input, err := buildContextInput(history, seam.TextContent("current request"), control.Decision.Mode == seam.ContinuationImport)
			if err != nil || !containsAll(input, "canonical prior user", "canonical prior answer", "current request") {
				t.Fatalf("import input=%q err=%v", input, err)
			}
		})
	}
}

func hostMCPThreadConfigMatches(server map[string]any, endpoint string) bool {
	return strings.HasPrefix(endpoint, "http://127.0.0.1:") && server["url"] == endpoint && server["enabled"] == true &&
		server["required"] == true && server["startup_readiness"] == "connection" &&
		server["startup_timeout_sec"] == 8 && server["tool_timeout_sec"] == hostToolTimeoutSec
}

func contentPtr(c seam.Content) *seam.Content { return &c }

func containsAll(s string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}
