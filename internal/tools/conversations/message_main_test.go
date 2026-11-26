package conversations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type messageMainProbe struct {
	sender, target seam.OpaqueID
	urgency        string
	events         []seam.AlertEvent
}

func (p *messageMainProbe) SendMainMessage(_ context.Context, _ context.Context, _ seam.OpaqueID, sender, target seam.OpaqueID, _ string, urgency string) (seam.InboxItem, error) {
	p.sender, p.target, p.urgency = sender, target, urgency
	return seam.InboxItem{ItemID: "item", ConversationID: "recipient-main", CreatedAt: time.Now(),
		AgentMessage: &seam.InboxAgentMessage{SenderName: "Assistant"}}, nil
}

func (p *messageMainProbe) Record(event seam.AlertEvent) { p.events = append(p.events, event) }
func (*messageMainProbe) Retire(string)                  {}

func TestMessageMainMounted(t *testing.T) {
	ctx := context.Background()
	probe := &messageMainProbe{}
	registry := tools.NewRegistry()
	registry.MustMountFamily(tools.AgentsFamily, MessageMainMember(ctx, probe, probe, nil))
	run := func(target, text, urgency string, work *seam.AcceptedWorkOrigin, delegated bool) tools.ToolResult {
		t.Helper()
		args := map[string]string{"action": "message_main", "standing_agent_id": target, "text": text}
		if urgency != "" {
			args["urgency"] = urgency
		}
		input, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		origin := &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI, Work: work,
			AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "origin"}}
		if work != nil {
			origin.Kind = "work"
		}
		execution := tools.ExecutionContext{OperationID: "send-op", StandingAgentID: "assistant", AcceptedOrigin: origin,
			PermissionTier:          seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
			IsDelegatedConversation: func(context.Context) (bool, error) { return delegated, nil }}
		result, err := registry.Run(tools.WithExecutionContext(ctx, execution), tools.ToolCall{ID: "call", Name: "agents", Arguments: input})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, tc := range []struct {
		target, text, cause string
		work                *seam.AcceptedWorkOrigin
		delegated           bool
	}{
		{"", "hi", "message_main_input_required", nil, false},
		{"prime", strings.Repeat("é", 8193), "message_main_text_too_long", nil, false},
		{"assistant", "hi", "message_main_self_send", nil, false},
		{"prime", "hi", "message_main_delegated", &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}, false},
		{"prime", "hi", "message_main_delegated", &seam.AcceptedWorkOrigin{OriginKind: "child"}, false},
		{"prime", "hi", "message_main_delegated", nil, true},
	} {
		result := run(tc.target, tc.text, "", tc.work, tc.delegated)
		var failure seam.TypedError
		if !result.IsError || json.Unmarshal([]byte(result.Content), &failure) != nil || failure.UnderlyingCause.Type != tc.cause {
			t.Fatalf("expected %s, got %+v", tc.cause, result)
		}
	}
	if probe.sender != "" {
		t.Fatal("refusal reached the producer")
	}
	normal := run("prime", strings.Repeat("é", 8192), "", &seam.AcceptedWorkOrigin{OriginKind: "wake"}, false)
	if normal.IsError || probe.sender != "assistant" || probe.target != "prime" || probe.urgency != "normal" || len(probe.events) != 0 {
		t.Fatalf("ordinary wake send did not preserve host attribution: %+v, %+v", normal, probe)
	}
	urgent := run("prime", "hi", "urgent", nil, false)
	if urgent.IsError || probe.urgency != "urgent" || len(probe.events) != 1 || probe.events[0].EventKind != seam.AlertAgentNotify ||
		probe.events[0].ConversationID != "recipient-main" {
		t.Fatalf("urgent send did not raise an Alerts event: %+v, %+v", urgent, probe)
	}
}
