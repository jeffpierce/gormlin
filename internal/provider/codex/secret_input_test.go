package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protect the private RPC boundary: a secure answer must not pass through the
// canonical tool executor or a bridge acknowledgement/debug payload.
func TestNativeSecretInputUsesPrivateRPCAndRedactedAcknowledgement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	service := askuser.New()
	var diagnostics bytes.Buffer
	log := slog.New(slog.NewTextHandler(&diagnostics, &slog.HandlerOptions{Level: slog.LevelDebug}))
	control := &seam.HostToolControl{
		Definitions:     []seam.ToolDefinition{{Name: "ask_user"}},
		WaitForOperator: func(string) bool { return true },
		Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) {
			t.Error("private input entered the persisted tool-result path")
			return seam.ToolResult{}, nil
		},
		SecretInput: func(ctx context.Context, callID string, question seam.SecretInputQuestion) (seam.SecretInputAnswer, error) {
			r, err := service.WaitSecret(ctx, askuser.Identity{PrincipalID: "operator", ConversationID: "conversation", OperationID: "operation", ToolCallID: callID},
				askuser.Request{Question: question.Question, Options: []askuser.Option{}, FreeformOnly: true})
			return seam.SecretInputAnswer{Outcome: r.Outcome, Text: r.Text, Labels: r.Labels}, err
		},
	}
	private := "fixture-private-answer-with-spaces "
	acknowledged := make(chan struct{})
	go func() {
		defer close(acknowledged)
		for ctx.Err() == nil {
			pending := service.Pending("operator")
			if len(pending) == 0 {
				time.Sleep(time.Millisecond)
				continue
			}
			q := pending[0]
			if !q.Secret || !q.FreeformOnly {
				t.Error("native private/freeform markers missing")
			}
			answer := askuser.Answer{QuestionID: q.ID, CommandID: "answer", Outcome: askuser.OutcomeTyped, Text: private}
			ack, err := service.Answer("operator", answer)
			if err != nil {
				t.Errorf("answer: %v", err)
				return
			}
			encoded, _ := json.Marshal(ack)
			if strings.Contains(string(encoded), private) || ack.Text != "" {
				t.Error("bridge acknowledgement exposed private answer")
			}
			if replay, err := service.Answer("operator", answer); err != nil || replay.Text != "" {
				t.Error("uncertain acknowledgement retry exposed/changed answer")
			}
			return
		}
	}()
	params := json.RawMessage(`{"isBlocking":true,"itemId":"i","threadId":"t","turnId":"u","questions":[{"id":"private-question","header":"Private","question":"Enter an answer","isSecret":true,"options":null}]}`)
	var result any
	var resultErr error
	evidence := (&Adapter{}).routeServerRequest(ctx, log, seam.DispatchRequest{HostTools: control}, nil,
		InboundMessage{Method: "item/tool/requestUserInput", Params: params, Reply: func(value any, err error) { result, resultErr = value, err }})
	<-acknowledged
	if resultErr != nil {
		t.Fatal(resultErr)
	}
	encoded, _ := json.Marshal(result)
	var native userInputResult
	if json.Unmarshal(encoded, &native) != nil {
		t.Fatal("native answer shape unavailable")
	}
	values := native.Answers["private-question"].Answers
	if len(values) != 1 || values[0] != private {
		t.Fatal("native RPC did not receive exact operator answer")
	}
	if strings.Contains(diagnostics.String(), private) {
		t.Fatal("diagnostics exposed private answer")
	}
	if len(evidence) != 1 || evidence[0].ProviderStatus != "server_request:operator_answered" {
		t.Fatalf("observation: %+v", evidence)
	}
}
