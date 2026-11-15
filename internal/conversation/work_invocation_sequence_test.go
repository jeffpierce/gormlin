package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkReplaySelectsExactEarlierSequence(t *testing.T) {
	s, producer, initial, _, _ := workStopFixture(t)
	origin := initial.command.WorkOriginID
	var commands []seam.WorkDispatchCommand
	var operations []seam.OpaqueID
	for sequence := uint64(1); sequence <= 3; sequence++ {
		command := initial.command
		command.CommandID, command.Sequence = seam.NewOpaqueID(), sequence
		operation := seam.NewOpaqueID()
		accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation}, CommandID: command.CommandID}
		raw, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		entry := workInvocationStored{Invocation: seam.WorkInvocation{InvocationID: seam.NewOpaqueID(), WorkOriginID: origin, Sequence: sequence, Command: command, Accepted: accepted}, CommandJSON: string(raw), OperationID: string(operation)}
		sendJSON, err := json.Marshal(seam.SendCommand{CommandID: command.CommandID, ConversationID: command.Target.ConversationID, StandingAgentID: command.Target.StandingAgentID})
		if err != nil {
			t.Fatal(err)
		}
		work.mu.Lock()
		work.invocations[origin] = append(work.invocations[origin], entry)
		work.mu.Unlock()
		journal.mu.Lock()
		journal.intents[string(operation)] = &dispatchIntent{OperationID: string(operation), CommandID: string(command.CommandID), CommandJSON: string(sendJSON), State: "completed"}
		journal.mu.Unlock()
		commands, operations = append(commands, command), append(operations, operation)
	}
	t.Cleanup(func() {
		journal.mu.Lock()
		for _, op := range operations {
			delete(journal.intents, string(op))
		}
		journal.mu.Unlock()
	})
	dispatch, err := s.NewWorkDispatch(producer, initial.owner, commands[1])
	if err != nil {
		t.Fatal(err)
	}
	_, replay, err := dispatch.Prepare(context.Background())
	if err != nil || replay == nil || replay.OperationID != operations[1] {
		t.Fatalf("earlier sequence did not replay: %+v %v", replay, err)
	}
	changed := commands[1]
	changed.Stream = !changed.Stream
	other, err := s.NewWorkDispatch(producer, initial.owner, changed)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = other.Prepare(context.Background())
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationActionConflict {
		t.Fatalf("changed earlier sequence was not refused: %v", err)
	}
	work.mu.Lock()
	work.invocations[origin] = append(work.invocations[origin], work.invocations[origin][1])
	work.mu.Unlock()
	if _, _, err = dispatch.Prepare(context.Background()); err == nil {
		t.Fatal("duplicate invocation sequence was accepted")
	}
}
