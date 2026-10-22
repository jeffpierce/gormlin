package codex

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAwaitTurnSelectsOnlyCorrelatedCompletedFinalAssistantItems(t *testing.T) {
	for _, tc := range []struct {
		name, delta, text, phase, status string
		wantDecision                     string
		wantReport, wantCompletionBody   bool
	}{
		{name: "exact deltas", delta: "answer", text: "answer", phase: "final_answer", status: "completed", wantDecision: "final_answer_completed", wantReport: true},
		{name: "completion body without deltas", text: "answer", phase: "final_answer", status: "completed", wantDecision: "final_answer_completed", wantReport: true, wantCompletionBody: true},
		{name: "mismatched body", delta: "partial", text: "answer", phase: "final_answer", status: "completed", wantDecision: "final_body_mismatch"},
		{name: "phase unknown", text: "answer", status: "completed", wantDecision: "phase_unavailable", wantCompletionBody: true},
		{name: "interrupted turn", text: "answer", phase: "final_answer", status: "interrupted", wantCompletionBody: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const thread, turn, item = "thread-1", "turn-1", "item-1"
			messages := make(chan InboundMessage, 3)
			if tc.delta != "" {
				messages <- InboundMessage{Method: notifyAgentMessageDelta, Params: rawJSON(t, map[string]string{
					"threadId": thread, "turnId": turn, "itemId": item, "delta": tc.delta,
				})}
			}
			phase := ""
			if tc.phase != "" {
				phase = `,"phase":"` + tc.phase + `"`
			}
			messages <- InboundMessage{Method: notifyItemCompleted, Params: json.RawMessage(`{"threadId":"` + thread + `","turnId":"` + turn + `","item":{"id":"` + item + `","type":"agentMessage","text":"` + tc.text + `"` + phase + `}}`)}
			messages <- InboundMessage{Method: notifyTurnCompleted, Params: rawJSON(t, map[string]any{
				"threadId": thread, "turnId": turn, "turn": map[string]string{"id": turn, "status": tc.status},
			})}
			sink := &hostTestSink{}
			var logs strings.Builder
			req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message-1"}}
			session := &seam.ProviderSession{ProviderSessionID: thread, ProviderTurnID: turn}
			host := hostTestDispatch(context.Background(), nil)
			adapter := New("binding", nil, slog.New(slog.NewTextHandler(&logs, nil)))
			out, err := adapter.awaitTurn(context.Background(), adapter.log, sink, req, session, messages, host)
			if tc.status == "failed" && err == nil {
				t.Fatal("failed turn was treated as successful")
			}
			if got := out.FinalAssistantReport != nil; got != tc.wantReport {
				t.Fatalf("report selected=%v want=%v outcome=%#v", got, tc.wantReport, out.FinalAssistantReport)
			}
			if tc.wantReport && (len(out.FinalAssistantReport.ProviderItemIDs) != 1 || out.FinalAssistantReport.ProviderItemIDs[0] != item) {
				t.Fatalf("report item identity was not preserved: %#v", out.FinalAssistantReport)
			}
			if tc.wantDecision != "" && !strings.Contains(logs.String(), "decision="+tc.wantDecision) {
				t.Fatalf("bounded report decision diagnostic missing %q: %s", tc.wantDecision, logs.String())
			}
			var completionBodies, phaseEvents int
			var itemID string
			for _, event := range sink.events {
				if event.ProviderPhase != nil {
					phaseEvents++
					if *event.ProviderPhase != tc.phase || event.ProviderItemID == nil || *event.ProviderItemID != item {
						t.Fatalf("phase observation=%v item=%v want=%q/%q", *event.ProviderPhase, event.ProviderItemID, tc.phase, item)
					}
				}
				if event.EventType != seam.StreamContentDelta || event.Delta == nil || len(event.Delta.Blocks) == 0 {
					continue
				}
				block := event.Delta.Blocks[0]
				if block.Text == tc.text {
					completionBodies++
					itemID = block.ProviderItemID
				}
			}
			wantBodies := 0
			if tc.wantCompletionBody || (tc.delta != "" && tc.delta == tc.text) {
				wantBodies = 1
			}
			if completionBodies != wantBodies || (wantBodies == 1 && itemID != item) {
				t.Fatalf("completion body count=%d item=%q want=%d/%q", completionBodies, itemID, wantBodies, item)
			}
			wantPhaseEvents := 0
			if tc.phase != "" {
				wantPhaseEvents = 1
			}
			if phaseEvents != wantPhaseEvents {
				t.Fatalf("phase event count=%d want=%d", phaseEvents, wantPhaseEvents)
			}
		})
	}
}

func rawJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
