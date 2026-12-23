package message

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalResponses(t *testing.T, p seam.DispatchRequest) goalClaudeWire {
	t.Helper()
	tr := &prefixTransport{script: []string{prefixReply(0, "", "")}}
	p.Binding.ModelBindingID, p.Binding.RouteTypeID, p.Binding.VendorModelID = prefixBinding, openai.SubscriptionRouteType, "gpt-6.3-astra"
	p.Binding.AccountID, p.Binding.RouteInstanceID, p.Binding.RouteGeneration = "account", "subscription", 1
	p.Command.ModelBindingID, p.Credential = prefixBinding, prefixCredential{}
	adapter, err := openai.NewSubscriptionAdapter(p.Binding, "https://api.openai.com", &http.Client{Transport: tr}, func() []seam.ToolDefinition {
		return []seam.ToolDefinition{{Name: "fs", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	p.History = p.History.WithRetainedSentKeyframes()
	if _, err = adapter.Dispatch(context.Background(), p, pacingGeminiSink{}); err != nil {
		t.Fatal(err)
	}
	w := (&prefixRig{t: t, transport: tr}).wires()[0]
	return goalClaudeWire{Tools: w.Tools, System: []byte(w.Instructions), Messages: w.Input}
}

// Open the transcript again with no in-memory frame cache, as after a restart.
func reloadGoalFrame(t *testing.T, root string, e *seam.TranscriptEntry) {
	t.Helper()
	open := func() *conversation.TranscriptFiles {
		f, err := conversation.NewTranscriptFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	raw, err := json.Marshal(e.Input)
	if err != nil {
		t.Fatal(err)
	}
	m := conversation.Message{MessageID: string(e.OperationID), ConversationID: "chat", Content: raw, SentKeyframe: e.SentKeyframe, HostPromptAppends: e.HostPromptAppends}
	_, ref, err := open().AppendMessage(context.Background(), m, int64(e.ConversationGeneration), "user", string(e.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	got, err := open().ReadMessage(context.Background(), "chat", ref)
	if err != nil {
		t.Fatal(err)
	}
	e.SentKeyframe, e.HostPromptAppends = got.SentKeyframe, got.HostPromptAppends
}

func TestGoalWirePrefix(t *testing.T) {
	for name, render := range map[string]func(*testing.T, seam.DispatchRequest) goalClaudeWire{"anthropic": claudeGoal, "responses": goalResponses} {
		for _, scenario := range []string{"lifecycle", "restart", "worker", "stopped"} {
			t.Run(name+"/"+scenario, func(t *testing.T) {
				root := t.TempDir()
				var history seam.Transcript
				var previous goalClaudeWire
				events := map[seam.OpaqueID][]seam.GoalControlEvent{}
				turns := []string{"chat", "goal_created", "automatic_continuation", "automatic_continuation", "goal_revised", "paused", "paused", "goal_resumed", "stopped", "stopped", "stopped"}
				if scenario == "worker" {
					turns = []string{"chat", "worker", "worker"}
				}
				if scenario == "stopped" {
					turns = []string{"goal_created", "stopped", "stopped", "stopped"}
				}
				for i, step := range turns {
					id := seam.OpaqueID(fmt.Sprintf("op%d", i))
					cmd := seam.SendCommand{Input: seam.TextContent(string(id)), Origin: &seam.AcceptedOrigin{}}
					cmd.ConversationID, cmd.OperationID = "chat", id
					var current []seam.GoalControlEvent
					var refs []seam.GoalReferenceContext
					s := promptSnapshot()
					if i >= 4 {
						s.Spec.Objective = "revised objective"
						s.GoalRevision++
					}
					switch step {
					case "chat":
						s = nil
					case "worker":
						s.WorkRole = "delegated"
						cmd.Origin.Work = &seam.AcceptedWorkOrigin{OriginKind: "child"}
						cmd.ConversationID = "worker-chat"
					case "paused", "stopped":
						target := seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: id, Generation: i}
						reader := &goalReadPages{pages: map[string]seam.GoalReadReply{"": {Goals: []seam.GoalView{{GoalID: s.GoalID, State: seam.GoalState(step), Target: seam.GoalTarget{StandingAgentID: "agent", Current: target}, Spec: s.Spec}}}}}
						var err error
						refs, err = readRelatedGoals(context.Background(), reader, "principal", target, time.Unix(int64(i), 0))
						if err != nil {
							t.Fatal(err)
						}
						s = nil
					default:
						cmd.Origin.Work = &seam.AcceptedWorkOrigin{OriginKind: "wake"}
						ev := seam.GoalControlEvent{DecisionID: id, Kind: seam.GoalControlEventKind(step), GoalID: s.GoalID, GoalRevision: s.GoalRevision}
						if step != "automatic_continuation" {
							ev.CommandReceipt = &seam.GoalControlCommandReceipt{ReceiptID: "sent"}
						}
						current = []seam.GoalControlEvent{ev}
					}
					if scenario == "worker" && i == 1 {
						history = seam.Transcript{}
						previous = goalClaudeWire{}
					}
					job := &dispatchJob{cmd: cmd, op: &opState{goalExecution: s, relatedGoalContext: refs, goalControlEvents: current}, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
					req := seam.DispatchRequest{Command: cmd, Binding: job.binding, History: history, GoalInstructions: acceptedGoalInstructions(s), HostGoalControlEvents: current, HostGoalControlHistory: events, RelatedGoalContext: refs, SkillsIndex: "stable"}
					if scenario != "restart" {
						req.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: cmd.Input}}}
					}
					job.setHarnessKeyframe(&req, "[hs fixture]")
					appendRelatedGoalPrompt(job, &req)
					p, err := (&Authority{}).prepareProviderContext(context.Background(), job, nil, req)
					if err != nil {
						t.Fatal(err)
					}
					w := render(t, p)
					if len(w.Tools) == 0 {
						t.Fatal("tools missing")
					}
					if len(current) > 0 && !bytes.Contains(w.Messages[len(w.Messages)-1], []byte(seam.HostGoalControlBegin)) {
						t.Error("current control is not on the newest message")
					}
					next := w
					next.Messages = append([]json.RawMessage(nil), w.Messages...)
					all := string(w.System) + string(goalItems(w.Messages))
					if strings.Contains(all, "GORMLIN_HOST_CONTROL block") == (step == "worker") {
						t.Errorf("%d %s: wrong owner guidance", i, step)
					}
					if len(previous.Messages) > 0 {
						if !bytes.Equal(previous.Tools, w.Tools) {
							t.Error("tools changed")
						}
						if name == "anthropic" {
							checkClaudeBreakpoints(t, previous.Messages, w.Messages)
						}
						if !bytes.Equal(previous.System, w.System) {
							t.Errorf("%d %s: system changed", i, step)
						}
						if at := firstInputChange(prefixWire{Input: previous.Messages}, prefixWire{Input: w.Messages}); at != -1 {
							t.Errorf("%d %s: message %d changed", i, step, at)
						}
					}
					if strings.Count(all, seam.HostGoalControlBegin) != len(events)+len(current) || strings.Contains(all, "late-receipt") || strings.Contains(all, "delivery_unconfirmed") {
						t.Errorf("%d: control snapshot changed", i)
					}
					if step == "paused" && strings.Count(all, "GORMLIN_RELATED_GOAL_REFERENCE_BEGIN") != 1 {
						t.Error("pause must be described once")
					}
					if step == "stopped" && (strings.Contains(currentHost(p), "Related goal context") || !strings.Contains(all, "no longer applies")) {
						t.Error("stopped goal repeated or not ended")
					}
					if step == "goal_revised" && !strings.Contains(currentHost(p), "revised objective") {
						t.Error("revision missing")
					}
					if step == "goal_resumed" && !strings.Contains(currentHost(p), "revised objective") {
						t.Error("resume missing")
					}
					previous = next
					p.History = history // retain canonical user input, never the projected history
					history = retainGoalTurn(p)
					entry := &history.Entries[len(history.Entries)-1]
					entry.OperationID = id
					if p.WorkingTurns != nil {
						entry.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{p.WorkingTurns.Turns[0], {Role: seam.WorkingTurnAssistant, Sequence: 1, Content: *entry.Response}}}
					}
					if scenario == "restart" {
						reloadGoalFrame(t, root, entry)
					}
					if len(current) > 0 {
						ev := current[0]
						ev.Delivery = &seam.GoalControlDelivery{State: "delivery_unconfirmed"}
						ev.CommandReceipt = &seam.GoalControlCommandReceipt{ReceiptID: "late-receipt"}
						events[id] = []seam.GoalControlEvent{ev}
					}
				}
			})
		}
	}
}

// Anthropic moves cache_control by design. Remove only that field on the
// message's own blocks, preserving even the raw bytes of nested tool data.
func checkClaudeBreakpoints(t *testing.T, before, after []json.RawMessage) {
	t.Helper()
	if len(after) <= len(before) {
		t.Fatal("history did not grow")
	}
	// Host-only additions are dynamic. The anchor is on the previous
	// cacheable user message, not necessarily the very last message.
	last := -1
	for i, raw := range before {
		var m struct {
			Role    string
			Content []struct {
				Cache json.RawMessage `json:"cache_control"`
			}
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		for _, block := range m.Content {
			if m.Role == "user" && len(block.Cache) > 0 {
				last = i
			}
		}
	}
	if last < 0 || !bytes.Equal(before[last], after[last]) {
		t.Error("previous user message or its cache anchor changed")
	}
	for _, messages := range [][]json.RawMessage{before, after} {
		for i, raw := range messages {
			var m struct {
				Role    string            `json:"role"`
				Content []json.RawMessage `json:"content"`
			}
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			anchor := false
			for j, b := range m.Content {
				d := json.NewDecoder(bytes.NewReader(b))
				if _, err := d.Token(); err != nil {
					t.Fatal(err)
				}
				for d.More() {
					start := d.InputOffset()
					key, err := d.Token()
					if err != nil {
						t.Fatal(err)
					}
					var value json.RawMessage
					if err = d.Decode(&value); err != nil {
						t.Fatal(err)
					}
					if key == "cache_control" {
						anchor = true
						m.Content[j] = append(bytes.Clone(b[:start]), b[d.InputOffset():]...)
					}
				}
			}
			if i == last && (!anchor || m.Role != "user") {
				t.Error("missing previous user breakpoint")
			}
			cleaned, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			messages[i] = cleaned
		}
	}
}
