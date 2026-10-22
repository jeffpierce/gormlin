package codex

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	askusertool "github.com/jeffpierce/gormlin/internal/tools/askuser"
)

func TestInstalledSchemaRequestUserInputUsesOperatorControl(t *testing.T) {
	service := askuser.New()
	handler := askusertool.Handler(service)
	control := &seam.HostToolControl{
		Definitions:     []seam.ToolDefinition{{Name: "ask_user"}},
		WaitForOperator: func(name string) bool { return name == "ask_user" },
		Execute: func(ctx context.Context, call seam.ToolCall) (seam.ToolResult, error) {
			origin := &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{
				Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}, ConversationID: "conversation",
			}}
			ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{
				OperationID: "operation", ToolCallID: string(call.ID), AcceptedOrigin: origin,
			})
			got, err := handler(ctx, tools.ToolCall{ID: string(call.ID), Name: call.Name, Arguments: call.Arguments})
			if err != nil {
				return seam.ToolResult{}, err
			}
			block := got.Blocks[0]
			return seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{{
				Type: seam.ContentBlockText, Text: block.Text, Data: json.RawMessage(block.Data),
			}}}}, nil
		},
	}
	params := json.RawMessage(`{"isBlocking":true,"itemId":"item-1","threadId":"thread-1","turnId":"turn-1","questions":[{"header":"Runtime","id":"runtime","question":"Which mode?","isOther":true,"isSecret":false,"options":[{"label":"Fast","description":"Prefer lower latency"},{"label":"Careful","description":"Prefer more deliberation"}]},{"header":"Context","id":"freeform","question":"What should I know?","isOther":false,"isSecret":false,"options":null}]}`)
	var got any
	var gotErr error
	msg := InboundMessage{Method: "item/tool/requestUserInput", Request: true, Params: params,
		Reply: func(value any, err error) { got, gotErr = value, err }}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		settled := 0
		for ctx.Err() == nil {
			pending := service.Pending("principal")
			if len(pending) != 0 {
				if pending[0].ID == "" {
					t.Errorf("operator prompt omitted identity")
					return
				}
				if pending[0].Question == "Runtime: Which mode?" && (len(pending[0].Options) != 2 || pending[0].Options[0].Description != "Prefer lower latency") {
					t.Errorf("operator prompt lost installed-schema options: %+v", pending[0].Options)
					return
				}
				if pending[0].Question == "Context: What should I know?" && !pending[0].FreeformOnly {
					t.Errorf("operator prompt lost freeform-only marker: %+v", pending[0])
					return
				}
				answer := askuser.Answer{QuestionID: pending[0].ID, CommandID: "operator-answer", Outcome: askuser.OutcomeSelected, Selected: []int{1}}
				if pending[0].FreeformOnly {
					if len(pending[0].Options) != 0 {
						t.Errorf("freeform-only prompt invented choices: %+v", pending[0].Options)
						return
					}
					answer = askuser.Answer{QuestionID: pending[0].ID, CommandID: "operator-answer-freeform", Outcome: askuser.OutcomeTyped, Text: "Remember the local workspace"}
				}
				_, err := service.Answer("principal", answer)
				if err != nil {
					t.Errorf("answer ask_user: %v", err)
					return
				}
				settled++
				if settled == 2 {
					return
				}
				continue
			}
			time.Sleep(time.Millisecond)
		}
	}()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	(&Adapter{}).routeServerRequest(ctx, log, seam.DispatchRequest{HostTools: control}, nil, msg)
	<-answered
	if gotErr != nil {
		t.Fatalf("request reply error: %v", gotErr)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var reply userInputResult
	if err := json.Unmarshal(encoded, &reply); err != nil {
		t.Fatal(err)
	}
	if got := reply.Answers["runtime"].Answers; len(got) != 1 || got[0] != "Careful" {
		t.Fatalf("answers = %v, want selected operator label", got)
	}
	if got := reply.Answers["freeform"].Answers; len(got) != 1 || got[0] != "Remember the local workspace" {
		t.Fatalf("freeform answers = %v, want typed operator response", got)
	}
}

func TestRequestUserInputUnsupportedShapesAreClassified(t *testing.T) {
	host := &seam.HostToolControl{Definitions: []seam.ToolDefinition{{Name: "ask_user"}}, Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) { return seam.ToolResult{}, nil }, WaitForOperator: func(string) bool { return true }}
	for _, test := range []struct{ name, params, want string }{
		{"secret", `{"isBlocking":true,"itemId":"i","threadId":"t","turnId":"u","questions":[{"header":"h","id":"q","question":"secret","isSecret":true,"options":[{"label":"a","description":""},{"label":"b","description":""}]}]}`, "secret_input_requires_secure_ui"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := userInputSupportReason(json.RawMessage(test.params), host); got != test.want {
				t.Fatalf("support reason = %q, want %q", got, test.want)
			}
		})
	}
	var replyErr error
	msg := InboundMessage{Method: "item/tool/requestUserInput", Request: true,
		Params: json.RawMessage(`{"isBlocking":true,"itemId":"i","threadId":"t","turnId":"u","questions":[{"header":"h","id":"q","question":"private prompt","isSecret":true,"options":[{"label":"a","description":""},{"label":"b","description":""}]}]}`),
		Reply:  func(_ any, err error) { replyErr = err }}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	evidence := (&Adapter{}).routeServerRequest(context.Background(), log, seam.DispatchRequest{HostTools: host}, nil, msg)
	if replyErr == nil || len(evidence) != 1 || evidence[0].ProviderStatus != "server_request:capability_error_secret_input_requires_secure_ui" {
		t.Fatalf("secret request was not refused on its RPC with a visible observation: reply=%v evidence=%+v", replyErr, evidence)
	}
}

func TestNonblockingRequestUserInputRunsAsyncAndRepliesOnCancel(t *testing.T) {
	started := make(chan struct{})
	control := &seam.HostToolControl{
		Definitions:     []seam.ToolDefinition{{Name: "ask_user"}},
		WaitForOperator: func(string) bool { return true },
		Execute: func(ctx context.Context, _ seam.ToolCall) (seam.ToolResult, error) {
			close(started)
			<-ctx.Done()
			return seam.ToolResult{}, ctx.Err()
		},
	}
	params := json.RawMessage(`{"isBlocking":false,"itemId":"item-1","threadId":"thread-1","turnId":"turn-1","questions":[{"header":"Runtime","id":"runtime","question":"Which mode?","options":[{"label":"Fast","description":"Prefer lower latency"},{"label":"Careful","description":"Prefer more deliberation"}]}]}`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replies := make(chan error, 2)
	msg := InboundMessage{Method: "item/tool/requestUserInput", Request: true, Params: params,
		Reply: func(_ any, err error) { replies <- err }}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	evidence := (&Adapter{}).routeServerRequest(ctx, log, seam.DispatchRequest{HostTools: control}, nil, msg)
	if len(evidence) != 1 || evidence[0].ProviderStatus != "server_request:operator_prompted_nonblocking" {
		t.Fatalf("nonblocking request observation = %+v", evidence)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("nonblocking prompt did not enter ask_user")
	}
	cancel()
	select {
	case err := <-replies:
		if err == nil {
			t.Fatal("cancelled nonblocking ask_user returned a fabricated success")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled nonblocking prompt did not own its reply")
	}
	select {
	case <-replies:
		t.Fatal("server request received more than one reply")
	default:
	}
}
