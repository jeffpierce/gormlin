package dagcontrol_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/daghold"
	"github.com/jeffpierce/gormlin/internal/tools/workercontrol"
)

// steer queues what someone types to the worker of a task.
func (r *turnRig) steer(key, text string) {
	r.t.Helper()
	if _, err := r.messages.SubmitInbox(r.ctx, seam.InboxSubmit{AttachmentCoordinate: r.workerChat(key), ItemID: seam.NewOpaqueID(), Content: seam.TextContent(text), Mode: "accumulate"}); err != nil {
		r.t.Fatal(err)
	}
}

// workerChat opens the task's conversation as the person would.
func (r *turnRig) workerChat(key string) seam.AttachmentCoordinate {
	r.t.Helper()
	opened, err := r.conversations.ResumeConversation(r.ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}, ConversationID: r.provider.seen(key)[0].conversation})
	if err != nil {
		r.t.Fatal(err)
	}
	return seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: opened.Conversation.ConversationID}
}

// steerReply is what the steering agent's tool call returned.
type steerReply struct {
	CommandID   seam.OpaqueID `json:"command_id"`
	Disposition string        `json:"disposition"`
	Command     *struct {
		State         string              `json:"state"`
		Reason        string              `json:"reason"`
		WithdrawnHold *seam.WithdrawnHold `json:"withdrawn_hold"`
		SteerDelivery *struct {
			Boundary string `json:"boundary"`
		} `json:"steer_delivery"`
	} `json:"command"`
	Error *struct {
		Message               string `json:"message"`
		Cause                 string `json:"cause"`
		PossibleControlEffect bool   `json:"possible_control_effect"`
	} `json:"error"`
}

// steerRig is a turnRig whose parent chat steers its workers with the real
// worker_control tool, and whose workers can run a command that never ends.
type steerRig struct {
	*turnRig
	mu      sync.Mutex
	replies map[string]steerReply
	running int
}

func openSteerRig(t testing.TB, root string, script map[string][]reply, options ...rigOption) *steerRig {
	t.Helper()
	s := &steerRig{replies: map[string]steerReply{}}
	object := json.RawMessage(`{"type":"object"}`)
	s.turnRig = openTurnRig(t, root, script, append(options, func(r *turnRig) {
		r.tier = seam.PermissionTierFull
		r.tools = append(r.tools, func(registry *tools.Registry) {
			registry.RegisterRich(tools.ToolDefinition{Name: "run_command", Description: "test tool", InputSchema: object}, func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
				s.mu.Lock()
				s.running++
				s.mu.Unlock()
				<-ctx.Done()
				return tools.ToolResult{}, ctx.Err()
			})
			registry.RegisterOperatorWait(daghold.Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
				return daghold.Handler(r.service)(ctx, call)
			})
			registry.RegisterRich(workercontrol.Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
				out, err := workercontrol.Handler(r.messages)(ctx, call)
				var asked struct{ Text, CommandID string }
				_ = json.Unmarshal(call.Arguments, &asked)
				var got steerReply
				if err == nil {
					err = json.Unmarshal([]byte(out.Content), &got)
				}
				if err != nil {
					t.Errorf("worker_control: %v", err)
				}
				s.mu.Lock()
				s.replies[asked.Text] = got
				s.mu.Unlock()
				return out, err
			})
		})
	})...)
	return s
}

func (s *steerRig) commandRuns() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running > 0
}

// operation is the worker operation the parent knows from the run.
func (s *steerRig) operation(id seam.OpaqueID, key string) seam.OpaqueID {
	s.t.Helper()
	s.until("an operation of "+key, func() bool {
		return s.store.Reconcile(s.ctx, id) == nil && len(s.task(id, key).Attempts) > 0 && s.task(id, key).Attempts[0].OperationID != ""
	})
	return s.task(id, key).Attempts[0].OperationID
}

// agentSteers has the parent chat's agent steer an operation and returns what
// its tool call answered.
func (s *steerRig) agentSteers(operation seam.OpaqueID, mode, text string) steerReply {
	s.t.Helper()
	args, _ := json.Marshal(map[string]string{"action": "steer", "operation_id": string(operation), "mode": mode, "text": text})
	s.provider.mu.Lock()
	s.provider.script[""] = append(s.provider.script[""], reply{calls: []seam.ToolCall{call("worker_control", string(args))}}, reply{text: "Sent."})
	s.provider.mu.Unlock()
	if _, err := s.messages.SubmitInbox(s.ctx, seam.InboxSubmit{AttachmentCoordinate: s.parent, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("Correct the worker."), Mode: "accumulate", RouteModel: &s.route.RouteModelIntent}); err != nil {
		s.t.Fatal(err)
	}
	var got steerReply
	s.until("the steer's reply", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		found := false
		got, found = s.replies[text]
		return found
	})
	return got
}

func (s *steerRig) wantInterrupted(got steerReply) {
	s.t.Helper()
	if got.Error != nil || got.Command == nil || got.Disposition != seam.LiveDispositionInterrupted || got.Command.SteerDelivery == nil || got.Command.SteerDelivery.Boundary != "next_turn" {
		s.t.Fatalf("receipt = %+v, command %+v, error %+v", got, got.Command, got.Error)
	}
}

// stopAfterForcefulSteer is the process that dies between the interrupted turn
// and the one that carries the steer.
func stopAfterForcefulSteer(root string) {
	t := &processTB{}
	held := &heldTurns{}
	s := openSteerRig(t, root, map[string][]reply{"play": {{calls: []seam.ToolCall{call("run_command", `{}`)}}}}, func(r *turnRig) { r.turns = held })
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the command", s.commandRuns)
	s.agentSteers(s.operation(id, "play"), "forceful", "Do it the new way.")
	s.until("the gap between turns", func() bool {
		return held.wasAsked() && strings.Contains(s.logs.String(), "msg=conversation.child.wake_suppressed")
	})
	if err := s.homes.Jobs.FlushActiveSet(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
