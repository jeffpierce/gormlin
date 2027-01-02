package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Ollama runs a 4,096-token window by default on a 16 GB machine, and Gormlin
// withholds its tool catalog there because the catalog cannot fit
// (tools_window.go). The built-in operating guide is host text the operator
// cannot shrink, and gormlin.md is about 6,000 tokens at the host's one
// bytes-to-tokens estimate (contextplan.EstimateBytes), more than
// that whole window. At 79854cee9 every such request is encoded with the full
// guide, so the window overflows before the first word of the person's input
// and Ollama refuses the turn as too long.
//
// These tests encode through the path dispatch takes: prepare observes the
// runner window from /api/ps, decideToolWindow withholds the catalog, then
// encodeWithPlan writes the body measured here.
const (
	guideWindowTrained = 32768 // what Gormlin plans and sends as num_ctx
	guideWindowSmall   = 4096  // what /api/ps reports the runner actually loaded
	guideWindowNormal  = 32768

	// guideWindowShare is the share of the window the standing block may take:
	// the same quarter HostToolsFit spends on the catalog, leaving the rest for
	// the conversation and the turn's input.
	guideWindowShare = 4
)

// standingGuideSeparator is provider.gormlinOperatingPromptSeparator, the one
// join between the built-in guide and the replacement framing.
const standingGuideSeparator = "\n\n---\n\n"

// standingFramingPrefix opens the replacement policy that follows the guide.
const standingFramingPrefix = "Gormlin standing-agent replacement policy:"

func TestGuideFitsSmallOllamaWindow(t *testing.T) {
	agentBlock := "Role:\n::role worker\ndesc: Fix one bug per task in your own worktree.\ntools[1]:\n  - \"*\"\n\nAgent instructions:\n::agent_instructions worker\nRead the brief, then the code. Smallest diff."
	for _, c := range []struct {
		name       string
		running    int64
		definition *seam.StandingAgentDefinition
		withheld   bool // the catalog does not fit this window, so tools are withheld
		fullGuide  bool
		revoked    bool
	}{
		// The shipped standing agent on a window Ollama actually runs.
		{name: "small_window_agent", running: guideWindowSmall, withheld: true,
			definition: &seam.StandingAgentDefinition{StandingAgentID: "agent", Revision: 7, Instructions: agentBlock}},
		// A present but empty definition is an explicit revocation; the framing
		// that carries it must survive a small window too.
		{name: "small_window_revocation", running: guideWindowSmall, withheld: true,
			definition: &seam.StandingAgentDefinition{StandingAgentID: "agent", Revision: 8}, revoked: true},
		// A normal window keeps the guide byte for byte.
		{name: "normal_window_guide_unchanged", running: guideWindowNormal,
			definition: &seam.StandingAgentDefinition{StandingAgentID: "agent", Revision: 7, Instructions: agentBlock}, fullGuide: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			adapter, req := guideWindowAdapter(t, guideWindowTrained, c.running)
			req.AgentDefinition = c.definition
			plan, standing := encodeStandingInstruction(t, adapter, req)

			window := plan.window.contextTokensForDecision()
			tokens := contextplan.EstimateBytes(len(standing))
			// One guide, shorter on a small window, never a second guide.
			full := provider.RequestStandingInstructions(req)
			fullGuide, guide := guidePortion(full), guidePortion(standing)
			t.Logf("window=%d (%s): standing %d bytes, %d tokens; guide %d of %d bytes; tools_withheld=%v",
				window, plan.window.contextDecisionBasis(), len(standing), tokens, len(guide), len(fullGuide), plan.tools.withheld)

			if plan.tools.withheld != c.withheld {
				t.Fatalf("tools_withheld=%v; this sample needs %v: catalog_tokens=%d window=%d", plan.tools.withheld, c.withheld, plan.tools.catalogTokens, plan.tools.windowTokens)
			}
			if c.revoked && !strings.Contains(standing, "Current standing-agent block: none.") {
				t.Fatalf("the revoked block did not survive the window: %.120q", standing)
			}
			if !strings.HasPrefix(fullGuide, guide) {
				t.Fatalf("the standing guide is not a prefix of the built-in guide: %d of %d bytes: %.80q", len(guide), len(fullGuide), guide)
			}
			if c.fullGuide {
				if standing != full {
					t.Fatalf("a normal window changed the standing block: %d bytes, want %d", len(standing), len(full))
				}
				return
			}
			if tokens > window/guideWindowShare {
				t.Fatalf("the standing block is %d estimated tokens of a %d-token window; it may take %d, so the input has no usable room",
					tokens, window, window/guideWindowShare)
			}
		})
	}
}

// Stop at the effect marker, after both the preflight and the final encode.
type guideEffect struct {
	seam.UsageObserver
	tokens int64
	stop   error
}

func (e *guideEffect) RecordEncodedGuide(n int64)                           { e.tokens = n }
func (e *guideEffect) BeforeEffect(context.Context, seam.UsageEffect) error { return e.stop }

func TestGuideEffectRecordsLoadedRunnerNotPreflight(t *testing.T) {
	adapter, req := guideWindowAdapter(t, guideWindowTrained, guideWindowSmall)
	req.ContextBudget = &seam.DispatchContextBudget{WindowTokens: guideWindowTrained}
	_, standing := encodeStandingInstruction(t, adapter, req)
	guide := guidePortion(standing)
	if guide == "" || guide == guidePortion(provider.RequestStandingInstructions(req)) {
		t.Fatal("expected the loaded runner to shorten the guide")
	}
	observer := &guideEffect{stop: errors.New("stop at effect")}
	req.UsageObserver = observer
	if _, err := adapter.Dispatch(context.Background(), req, &ollamaTestSink{}); !errors.Is(err, observer.stop) {
		t.Fatalf("expected effect marker: %v", err)
	}
	if want := contextplan.EstimateBytes(len(guide) + len(standingGuideSeparator)); observer.tokens != want {
		t.Fatalf("recorded %d tokens; encoded guide alone is %d", observer.tokens, want)
	}
}

// The Chat meter has only the selected route identity, not an adapter. Check
// the lookup against every route this adapter accepts, including the boundary.
func TestToolWindowPolicyMatchesOllamaAdapter(t *testing.T) {
	for _, route := range []seam.OpaqueID{localRoute, cloudRoute, relayRoute} {
		policy := provider.HostToolWindowPolicyForRoute(route, seam.ExecutionModeOrdinary)
		if policy == nil {
			t.Fatalf("no tool policy for %s", route)
		}
		adapter := &Adapter{}
		for window, fits := range map[int64]bool{0: true, 8192: false, 57087: false, 57088: true, 65536: true} {
			if policy.HostToolsFit(14272, window) != fits || adapter.HostToolsFit(14272, window) != fits {
				t.Fatalf("%s: estimate and adapter must both report fits=%v at window %d", route, fits, window)
			}
		}
	}
}

// guidePortion is the built-in guide inside a standing system message: text
// before the one separator, or nothing when the message carries only framing.
func guidePortion(standing string) string {
	if i := strings.Index(standing, standingGuideSeparator); i >= 0 {
		return standing[:i]
	}
	if strings.HasPrefix(standing, standingFramingPrefix) {
		return ""
	}
	return standing
}

// encodeStandingInstruction runs the pre-send decisions a dispatch makes and
// returns the plan with the standing system message the encoded body carries.
func encodeStandingInstruction(t *testing.T, adapter *Adapter, req seam.DispatchRequest) (*requestPlan, string) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	facts, window, err := adapter.prepare(context.Background(), log, req)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	plan := &requestPlan{temperature: decideTemperature(req, facts), window: window}
	plan.tools.decision = facts.tools
	if err := adapter.decideToolWindow(log, req, plan); err != nil {
		t.Fatalf("decideToolWindow: %v", err)
	}
	body, _, err := adapter.encodeWithPlan(req, false, plan, nil)
	if err != nil {
		t.Fatalf("encodeWithPlan: %v", err)
	}
	var encoded struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &encoded); err != nil {
		t.Fatalf("decode encoded body: %v", err)
	}
	for _, message := range encoded.Messages {
		if message.Role == "system" && strings.Contains(message.Content, standingFramingPrefix) {
			return plan, message.Content
		}
	}
	t.Fatalf("no standing system message in %d encoded messages: %.200q", len(encoded.Messages), body)
	return plan, ""
}

// guideWindowAdapter is one local Ollama whose plan sends guideWindowTrained
// as num_ctx while its loaded runner reports running, and whose catalog is far
// larger than a small window can hold.
func guideWindowAdapter(t *testing.T, trained, running int64) (*Adapter, seam.DispatchRequest) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = fmt.Fprintf(w, `{"models":[{"name":"model:latest","model":"model:latest","size":1000,"details":{"context_length":%d}}]}`, trained)
		case "/api/show":
			_, _ = fmt.Fprintf(w, `{"capabilities":["completion"],"model_info":{"llama.context_length":%d}}`, trained)
		case "/api/ps":
			_, _ = fmt.Fprintf(w, `{"models":[{"name":"model:latest","model":"model:latest","context_length":%d}]}`, running)
		case "/api/chat":
			_, _ = io.WriteString(w, `{"model":"model:latest","done":true,"done_reason":"load"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: localRoute,
		RouteGeneration: 1, VendorModelID: "model:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), guideWindowCatalog(), nil)
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}
	req := seam.DispatchRequest{Binding: binding, Credential: localTestCredential{},
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-guide-window"}, ModelBindingID: binding.ModelBindingID,
			ExecutionMode: seam.ExecutionModeOrdinary,
			Input:         seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "what does the log say?"}}}}}
	return adapter, req
}

// guideWindowCatalog is a host catalog of Gormlin's size in shape: many tools,
// each a name, a sentence and an object schema.
func guideWindowCatalog() func() []seam.ToolDefinition {
	schema := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"Relative path inside the workspace root"},"recursive":{"type":"boolean"}},"required":["path"]}`)
	return func() []seam.ToolDefinition {
		defs := make([]seam.ToolDefinition, 0, 40)
		for i := 0; i < 40; i++ {
			defs = append(defs, seam.ToolDefinition{Name: fmt.Sprintf("tool_%02d", i),
				Description: "Read, edit, list or search one file in the workspace under the operator's permission rules.", InputSchema: schema})
		}
		return defs
	}
}
