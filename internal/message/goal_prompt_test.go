package message

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type promptGoal struct{ seam.GoalExecutionSnapshot }

func (g promptGoal) CaptureGoalExecution(context.Context, seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: g.GoalExecutionSnapshot}, nil
}

func (g promptGoal) GoalExecutionForOperation(context.Context, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: g.GoalExecutionSnapshot}, nil
}

func promptSnapshot() *seam.GoalExecutionSnapshot {
	return &seam.GoalExecutionSnapshot{GoalID: "goal", GoalRevision: 1, WorkRole: "primary",
		Spec: seam.GoalSpec{Objective: "first objective", Constraints: []string{"keep <this> & that"},
			Steps: []seam.GoalStep{{Text: "secret step", Status: "done"}}}}
}

func TestGoalPromptSubscriptionPrefix(t *testing.T) {
	r := newPrefixRig(t, prefixReply(0, "fs", "{}"), prefixReply(1, "exec", "{}"), prefixReply(2, "", ""), prefixReply(3, "", ""))
	r.authority.goalExecutions = promptGoal{*promptSnapshot()}
	r.turn("one")
	r.turn("two")
	wires := r.wires()
	if len(wires) != 4 {
		t.Fatalf("got %d requests", len(wires))
	}
	for i, w := range wires {
		if bytes.Count(goalItems(w.Input), []byte("first objective")) != 1 {
			t.Errorf("request %d must carry one goal", i)
		}
		if i > 0 {
			if at := firstInputChange(wires[i-1], w); at != -1 {
				t.Errorf("request %d changed input %d", i, at)
			}
		}
	}
}

func goalTurn(t *testing.T, s *seam.GoalExecutionSnapshot, h seam.Transcript) seam.DispatchRequest {
	t.Helper()
	job := &dispatchJob{op: &opState{goalExecution: s}, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	req := seam.DispatchRequest{Binding: job.binding, History: h, Command: seam.SendCommand{Input: seam.TextContent("question")}, GoalInstructions: acceptedGoalInstructions(s), SkillsIndex: "stable"}
	job.setHarnessKeyframe(&req, "[hs fixture]")
	p, err := (&Authority{}).prepareProviderContext(context.Background(), job, nil, req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func retainGoalTurn(p seam.DispatchRequest) seam.Transcript {
	h := p.History
	h.Conversation.Generation++
	response := seam.TextContent("answer")
	h.Entries = append(h.Entries, seam.TranscriptEntry{ConversationGeneration: h.Conversation.Generation, Input: p.Command.Input, Response: &response, SentKeyframe: &p.Keyframe, HostPromptAppends: p.HostPromptAppends})
	return h
}

func currentHost(p seam.DispatchRequest) string {
	var b strings.Builder
	for _, block := range p.CurrentPromptInput().Blocks {
		if block.HostPromptMetadata {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

type goalClaudeWire struct {
	Tools    json.RawMessage
	System   json.RawMessage
	Messages []json.RawMessage
}

func claudeGoal(t *testing.T, p seam.DispatchRequest) goalClaudeWire {
	t.Helper()
	turns := anthropic.TurnsFromTranscript(p.History.WithRetainedSentKeyframes())
	if p.WorkingTurns != nil {
		turns = append(turns, anthropic.TurnsFromWorkingSequence(*p.CurrentPromptWorkingTurns())...)
	} else {
		turns = append(turns, anthropic.TurnsFromCanonical(p.CurrentPromptInput())...)
	}
	raw, _, err := anthropic.BuildAPIRequestReport(anthropic.RequestInput{Model: "claude-opus-4-6", MaxTokens: 1024, EnablePromptCache: true, Tools: []map[string]any{{"name": "fs", "input_schema": map[string]string{"type": "object"}}}, Messages: turns, System: []anthropic.SystemBlock{{Type: "text", Text: provider.HostContextInstructions(p)}}})
	if err != nil {
		t.Fatal(err)
	}
	var w goalClaudeWire
	if err = json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestGoalPromptClaudeRevision(t *testing.T) {
	s := promptSnapshot()
	first := goalTurn(t, s, seam.Transcript{})
	a := claudeGoal(t, first)
	s.GoalRevision++
	s.Spec.Objective = "second objective"
	b := claudeGoal(t, goalTurn(t, s, retainGoalTurn(first)))
	if !bytes.Equal(a.System, b.System) || bytes.Contains(a.System, []byte("objective")) {
		t.Error("goal changed Claude system")
	}
	if len(b.Messages) <= len(a.Messages) || !bytes.Contains(b.Messages[len(b.Messages)-1], []byte("second objective")) {
		t.Fatal("missing new goal on new turn")
	}
	for i := range a.Messages {
		if !bytes.Equal(a.Messages[i], b.Messages[i]) {
			t.Errorf("Claude message %d changed", i)
		}
	}
}

func TestGoalPromptWorker(t *testing.T) {
	s := promptSnapshot()
	s.WorkRole = "delegated"
	s.ActivationReceipt = &seam.GoalReceipt{ReceiptID: "private-receipt"}
	p := goalTurn(t, s, seam.Transcript{})
	text := currentHost(p) + provider.HostContextInstructions(p)
	for _, bad := range []string{"secret step", "objective", "permissions", "private-receipt", "target", "completion_criteria"} {
		if strings.Contains(text, bad) {
			t.Errorf("leaked %s", bad)
		}
	}
	if !strings.Contains(text, s.Spec.Constraints[0]) || !strings.Contains(text, "do not complete, revise, or control the parent goal") {
		t.Error("constraint not verbatim")
	}
	s.Spec.Permissions = []string{"fs.read"}
	if !strings.Contains(currentHost(goalTurn(t, s, seam.Transcript{})), "fs.read") {
		t.Error("missing permission")
	}
}

func TestGoalPromptLifecycle(t *testing.T) {
	s := promptSnapshot()
	var h seam.Transcript
	check := func(want string) {
		t.Helper()
		p := goalTurn(t, s, h)
		got := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(currentHost(p)), "[hs fixture]"))
		if (want == "") != (got == "") || !strings.Contains(got, want) || provider.HostContextInstructions(p) != "stable" {
			t.Errorf("want goal addition %q, got %d bytes, system %d", want, len(got), len(provider.HostContextInstructions(p)))
		}
		h = retainGoalTurn(p)
	}
	check("first objective")
	s.GoalRevision++
	check("")
	s.Spec.Objective = "changed"
	check("changed")
	check("")
	compact, err := contextplan.Project(seam.DispatchRequest{History: h}, &seam.ContextCheckpoint{Method: seam.ContextSummaryMethod, Summary: "past", CoveredGeneration: h.Conversation.Generation})
	if err != nil {
		t.Fatal(err)
	}
	h = compact.History
	check("changed")
	s.GoalID = "another"
	check("no longer applies")
	check("")
	s = nil
	check("no longer applies")
	check("")
}

func TestGoalPromptPolicyRestore(t *testing.T) {
	s := promptSnapshot()
	first := goalTurn(t, s, seam.Transcript{})
	next := goalTurn(t, s, retainGoalTurn(first))
	f := newDiscardRestore(t, func(*policySummaryCursor) {}, false)
	f.job.op.goalExecution = s
	for _, p := range []seam.DispatchRequest{first, next} {
		p.SkillsIndex = ""
		p.Command.ConversationID = f.job.cmd.ConversationID
		canonical := p
		canonical.HostPromptAppends = nil
		canonical.Keyframe = "unmeasured"
		state := policyCheckpointState{Canonical: capturePolicyRequest(canonical), Pending: capturePolicyRequest(p)}
		if _, err := f.a.reconstructPolicyRequest(context.Background(), f.job, state); err != nil {
			t.Fatal(err)
		}
		restored := *f.job.policyPendingRequest

		a, b := claudeGoal(t, p), claudeGoal(t, restored)
		if !bytes.Equal(a.System, b.System) || !bytes.Equal(goalItems(a.Messages), goalItems(b.Messages)) || bytes.Count(goalItems(b.Messages), []byte("first objective")) != 1 {
			t.Fatal("park lost or changed goal bytes")
		}
	}
}

func goalItems(items []json.RawMessage) []byte {
	var b bytes.Buffer
	for _, item := range items {
		b.Write(item)
	}
	return b.Bytes()
}
