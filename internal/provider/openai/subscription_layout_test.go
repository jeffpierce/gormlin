package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type layoutWire struct {
	Instructions   *string `json:"instructions"`
	PromptCacheKey *string `json:"prompt_cache_key"`
	Input          []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"input"`
}

func layoutRequest() seam.DispatchRequest {
	return seam.DispatchRequest{
		Binding:         seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType, VendorModelID: "gpt-6.3-astra"},
		Command:         seam.SendCommand{ConversationID: "conversation-private-name", Input: seam.TextContent("the question")},
		AgentDefinition: &seam.StandingAgentDefinition{Instructions: "agent rules"},
		SkillsIndex:     "skills list",
		History:         seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("earlier question")}}},
	}
}

func layoutOf(t *testing.T, req seam.DispatchRequest) layoutWire {
	t.Helper()
	prepared, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeSubscriptionResponsesRequest(prepared)
	if err != nil {
		t.Fatal(err)
	}
	var wire layoutWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire
}

// Host text that differs from turn to turn goes after the conversation. In
// front of it, each change would make OpenAI process the whole history again.
func TestSubscriptionChangingHostTextFollowsTheConversation(t *testing.T) {
	plain := layoutOf(t, layoutRequest())
	if plain.Instructions != nil {
		t.Fatalf("top-level instructions are never cached: %q", *plain.Instructions)
	}
	if len(plain.Input) != 4 || plain.Input[0].Role != "developer" || !strings.Contains(plain.Input[0].Content, "agent rules") ||
		plain.Input[1].Role != "developer" || !strings.HasSuffix(plain.Input[1].Content, "skills list") || !strings.Contains(plain.Input[1].Content, "GORMLIN_HOST_CONTROL block") || plain.Input[3].Content != "the question" {
		t.Fatalf("stable layout: %+v", plain.Input)
	}
	withEvents := layoutRequest()
	withEvents.HostGoalControlHistory = map[seam.OpaqueID][]seam.GoalControlEvent{"old": {{Kind: seam.GoalControlResumed}}}
	withControl := layoutOf(t, withEvents)
	if !slices.Equal(plain.Input, withControl.Input) {
		t.Error("goal events moved the stable instructions")
	}
	for name, change := range map[string]struct {
		text  string
		apply func(*seam.DispatchRequest)
	}{
		"goal":         {"goal revision 7", func(r *seam.DispatchRequest) { r.GoalInstructions = "goal revision 7" }},
		"related goal": {"GORMLIN_RELATED_GOAL_REFERENCE_BEGIN", func(r *seam.DispatchRequest) { r.RelatedGoalContext = []seam.GoalReferenceContext{{GoalID: "goal"}} }},
		"checkpoint": {"GORMLIN_HOST_CONTEXT_CHECKPOINT", func(r *seam.DispatchRequest) {
			r.ContextCheckpointFact = &seam.ContextCheckpointFact{ID: "cp", ConversationID: r.Command.ConversationID, CreatedByOperationID: "op", CreatedAt: time.Unix(1, 0)}
		}},
		"no effect": {"GORMLIN_HOST_CONTEXT_PREPARATION_NO_EFFECT", func(r *seam.DispatchRequest) {
			r.Command.OperationID = "op"
			r.ContextPreparationNoEffect = &seam.ContextPreparationNoEffect{ObservedAt: time.Unix(1, 0),
				Target: seam.ContextCheckpointTarget{ConversationID: r.Command.ConversationID, OperationID: "op"}}
		}},
		"recovery": {"an earlier attempt failed", func(r *seam.DispatchRequest) {
			r.History.Recovery = &seam.HarnessRecovery{Text: "an earlier attempt failed"}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			req := layoutRequest()
			change.apply(&req)
			got := layoutOf(t, req)
			if len(got.Input) != len(plain.Input)+1 {
				t.Fatalf("input items = %d, want one more than %d: %+v", len(got.Input), len(plain.Input), got.Input)
			}
			for i := range plain.Input {
				if got.Input[i] != plain.Input[i] {
					t.Errorf("item %d changed: %+v", i, got.Input[i])
				}
			}
			last := got.Input[len(got.Input)-1]
			if last.Role != "developer" || !strings.Contains(last.Content, change.text) {
				t.Errorf("changing text is not the closing developer message: %+v", last)
			}
		})
	}
}

// Only this route moves the text: the API-key route keeps its order, and a
// summary request, which has no history to reuse, keeps its task in front.
func TestSubscriptionLayoutLeavesOtherRequestsAlone(t *testing.T) {
	req := layoutRequest()
	req.Binding.RouteTypeID, req.GoalInstructions = RouteType, "goal revision 7"
	prepared, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	goal, skills := strings.Index(string(prepared), "goal revision 7"), strings.Index(string(prepared), "skills list")
	if strings.Contains(string(prepared), "prompt_cache_key") || goal < 0 || goal > skills || skills > strings.Index(string(prepared), "earlier question") {
		t.Errorf("API-key request changed: %s", prepared)
	}
	summary := layoutRequest()
	summary.AgentDefinition, summary.SkillsIndex = nil, ""
	summary.Purpose, summary.ContextPreparationInstructions = seam.PurposeContextCompaction, "summarize this"
	summary.ContextCheckpointFact = &seam.ContextCheckpointFact{ID: "cp", ConversationID: summary.Command.ConversationID, CreatedByOperationID: "op", CreatedAt: time.Unix(1, 0)}
	got := layoutOf(t, summary)
	if first := got.Input[0]; first.Role != "developer" || !strings.HasPrefix(first.Content, "summarize this") || !strings.Contains(first.Content, "CHECKPOINT") ||
		got.Input[len(got.Input)-1].Content != "the question" {
		t.Errorf("summary request changed order: %+v", got.Input)
	}
}

func TestSubscriptionPromptCacheKey(t *testing.T) {
	first, other := layoutRequest(), layoutRequest()
	other.Command.ConversationID = "another"
	a, b, c := layoutOf(t, first).PromptCacheKey, layoutOf(t, first).PromptCacheKey, layoutOf(t, other).PromptCacheKey
	if a == nil || b == nil || c == nil || *a != *b || *a == *c {
		t.Fatalf("key is not one per conversation: %v %v %v", a, b, c)
	}
	if len(*a) > 64 || strings.Trim(*a, "0123456789abcdef") != "" {
		t.Errorf("key %q is not a short opaque value", *a)
	}
	other.Command.ConversationID = ""
	if key := layoutOf(t, other).PromptCacheKey; key != nil {
		t.Errorf("a request with no conversation got key %q", *key)
	}
}

func TestPromptLayoutKeyOnlyAtDebug(t *testing.T) {
	for _, level := range []slog.Level{slog.LevelInfo, slog.LevelDebug} {
		var logs bytes.Buffer
		obs := dispatchObs{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: level}))}
		obs.promptLayout(context.Background(), []byte(`{"prompt_cache_key":"test-key"}`))
		if !strings.Contains(logs.String(), `level=INFO msg="openai subscription prompt layout"`) || strings.Contains(logs.String(), "test-key") != (level == slog.LevelDebug) {
			t.Fatalf("%s: %s", level, logs.String())
		}
	}
}
