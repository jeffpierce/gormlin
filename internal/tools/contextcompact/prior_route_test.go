package contextcompact

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type priorHandoffStore struct{ transcriptStore }

func (s priorHandoffStore) ReadHandoffRoute(_ context.Context, id seam.OpaqueID) (string, string, error) {
	if id != "conversation" {
		return "", "", nil
	}
	return "daily_notes", "resume_here", nil
}
func TestUnroutedCloseoutUsesOnlyThisChatsSavedDestinations(t *testing.T) {
	store := priorHandoffStore{transcriptStore{transcript: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 7}}}}
	var got seam.ContextRolloverStart
	h := Handler(Config{Store: store, RequestControlled: func(_ context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
		got = in
		return seam.ContextRollover{}, nil
	}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) { return nil, nil }})
	ctx := acceptedContext("call")
	e := tools.ExecutionContextFrom(ctx)
	e.ExplicitPersonalPalaceDatabase = "personal_only"
	ctx = tools.WithExecutionContext(ctx, e)
	call := tools.ToolCall{ID: "call", Name: ToolName, Arguments: json.RawMessage(`{"action":"controlled","session_summary":"summary","handoff":"next"}`)}
	result, err := h(ctx, call)
	if err != nil || result.IsError || got.Scope == nil || got.Scope.Personal != "personal_only" || got.Scope.Sessions != "daily_notes" || got.Scope.Handoff != "resume_here" {
		t.Fatalf("scope=%+v result=%+v err=%v", got.Scope, result, err)
	}
	got = seam.ContextRolloverStart{}
	call.Arguments = json.RawMessage(`{"action":"controlled","session_summary":"summary","handoff":"next","scope":{"sessions":"different"}}`)
	if result, err = h(ctx, call); err != nil || !result.IsError || got.Scope != nil {
		t.Fatalf("partial route borrowed an unrelated destination: %+v %v", result, err)
	}
}
