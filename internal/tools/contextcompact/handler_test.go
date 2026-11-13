package contextcompact

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type transcriptStore struct {
	seam.MessageStore
	transcript seam.Transcript
}

func (s transcriptStore) LoadTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error) {
	return s.transcript, nil
}

func acceptedContext(callID string) context.Context {
	origin := &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI, AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint:     seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"},
		AttachmentID: "attachment", AttachmentRevision: 3, ConversationID: "conversation"}}
	writer := seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "agent", OperationID: "operation", UsageAttemptID: "attempt"}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation", ToolCallID: callID,
		StandingAgentID: "agent", ConfigRevision: seam.ConfigRevisionString("revision"), AcceptedOrigin: origin, Writer: writer})
	return seam.WithWriter(ctx, writer)
}

func TestControlledSubmitsHostQualifiedRequestAndReturnsCompactPendingReceipt(t *testing.T) {
	store := transcriptStore{transcript: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "head-7", Generation: 7}}}
	var got seam.ContextRolloverStart
	config := Config{Store: store, RequestControlled: func(_ context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
		got = in
		return seam.ContextRollover{
			CommandID: in.CommandID, Phase: "started", PreparedSession: "DO NOT RETURN SESSION BODY", PreparedHandoff: "DO NOT RETURN HANDOFF BODY",
			Predecessor: seam.ConversationCoordinate{ConversationID: "conversation", HeadID: "head-7", Generation: 7}}, nil
	},
		RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) { return nil, nil }}
	args := json.RawMessage(`{"action":"controlled","session_summary":"session body","handoff":"handoff body","profile":"base","scope":{"handoff":"handoff-override"}}`)
	call := tools.ToolCall{ID: "call-1", Name: ToolName, Arguments: args}
	result, err := Handler(config)(acceptedContext(call.ID), call)
	if err != nil || result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if got.CommandID == "" || got.SourceOperationID != "operation" || got.Trigger != "keyframe-prompted" || got.ExpectedHeadID != "head-7" || got.ExpectedGeneration != 7 || got.Writer.OperationID != "operation" || got.Writer.UsageAttemptID != "attempt" {
		t.Fatalf("request=%+v", got)
	}
	if got.Profile != "base" || got.Scope == nil || got.Scope.Handoff != "handoff-override" || got.Scope.Sessions != "" {
		t.Fatalf("profile overlay was rewritten or widened: %+v", got)
	}
	wantDigest, _ := digest(digestSource{SessionSummary: "session body", Handoff: "handoff body", Profile: "base",
		Scope: &seam.PalaceBootstrapScope{Handoff: "handoff-override"}})
	if got.SourceDigest != wantDigest {
		t.Fatalf("digest=%s want=%s", got.SourceDigest, wantDigest)
	}
	if strings.Contains(result.Content, "DO NOT RETURN") || strings.Contains(result.Content, "session body") || strings.Contains(result.Content, "handoff body") || !strings.Contains(result.Content, `"phase":"requested"`) || !strings.Contains(result.Content, "head-7") {
		t.Fatalf("unsafe or inaccurate response: %s", result.Content)
	}
	if got.CommandID != commandID("operation", call.ID) {
		t.Fatal("request command id is not stable operation/call hash")
	}
}

func TestControlledRolloverPinsTheWorkspaceProfileRoute(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := palace.Open(ctx, filepath.Join(root, "store"), "identity-personal", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	roles := seam.PalaceBootstrapScope{Personal: "identity-personal", Shared: "identity-shared", About: "identity-about",
		Project: "base-project", Sessions: "base-sessions", Handoff: "base-handoff"}
	for _, database := range []string{"identity-personal", "identity-shared", "identity-about", "base-project", "base-sessions", "base-handoff", "local-project", "local-sessions", "local-handoff"} {
		if database != "identity-personal" {
			if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + database, Name: database}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "base", Roles: &roles}}); err != nil {
		t.Fatal(err)
	}
	workspaceRoot := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	config := "profile: base\nproject: local-project\nsessions: local-sessions\nhandoff: local-handoff\n"
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".palace.toon"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	call := tools.ToolCall{ID: "call-workspace-rollover", Name: ToolName,
		Arguments: json.RawMessage(`{"action":"controlled","session_summary":"summary","handoff":"handoff"}`)}
	callCtx := acceptedContext(call.ID)
	execution := tools.ExecutionContextFrom(callCtx)
	execution.WorkspaceRoot = workspaceRoot
	callCtx = tools.WithExecutionContext(callCtx, execution)
	var got seam.ContextRolloverStart
	configService := Config{Store: transcriptStore{transcript: seam.Transcript{Conversation: seam.Conversation{
		ConversationID: "conversation", HeadID: "head-7", Generation: 7}}}, Bootstrap: palace.NewBootstrapService(store, store, log),
		RequestControlled: func(_ context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
			got = in
			return seam.ContextRollover{CommandID: in.CommandID,
				Predecessor: seam.ConversationCoordinate{ConversationID: "conversation", HeadID: "head-7", Generation: 7}}, nil
		}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) { return nil, nil }}
	result, err := Handler(configService)(callCtx, call)
	if err != nil || result.IsError {
		t.Fatalf("workspace rollover failed: result=%+v err=%v", result, err)
	}
	want := seam.PalaceBootstrapScope{Personal: "identity-personal", Shared: "identity-shared", About: "identity-about",
		Project: "local-project", Sessions: "local-sessions", Handoff: "local-handoff"}
	if got.Profile != "base" || got.Scope == nil || *got.Scope != want {
		t.Fatalf("rollover did not pin the resolved workspace route: profile=%q scope=%+v", got.Profile, got.Scope)
	}
}

func TestSummarizeRequestsCurrentOperationOnly(t *testing.T) {
	var operation seam.OpaqueID
	config := Config{Store: transcriptStore{}, RequestControlled: func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
		t.Fatal("controlled callback called")
		return seam.ContextRollover{}, nil
	},
		RequestSummarize: func(_ context.Context, id seam.OpaqueID, _ string) (*seam.ContextCheckpointFact, error) {
			operation = id
			return nil, nil
		}}
	call := tools.ToolCall{ID: "call-s", Name: ToolName, Arguments: json.RawMessage(`{"action":"summarize"}`)}
	result, err := Handler(config)(acceptedContext(call.ID), call)
	if err != nil || result.IsError || operation != "operation" || !strings.Contains(result.Content, `"phase":"requested"`) {
		t.Fatalf("result=%+v operation=%s err=%v", result, operation, err)
	}
}

func TestRejectsUnacceptedOrOversizedRequestsBeforeCallbacks(t *testing.T) {
	called := false
	config := Config{Store: transcriptStore{}, RequestControlled: func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
		called = true
		return seam.ContextRollover{}, nil
	}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) {
		called = true
		return nil, nil
	}}
	call := tools.ToolCall{ID: "call", Name: ToolName, Arguments: json.RawMessage(`{"action":"summarize"}`)}
	result, err := Handler(config)(context.Background(), call)
	if err != nil || !result.IsError || called {
		t.Fatalf("result=%+v called=%v err=%v", result, called, err)
	}
	call.Arguments = json.RawMessage(`{"action":"controlled","session_summary":"x","handoff":"y","scope":{"personal":"identity-db"}}`)
	result, err = Handler(config)(acceptedContext(call.ID), call)
	if err != nil || !result.IsError || called {
		t.Fatalf("invalid payload reached callback: %+v called=%v err=%v", result, called, err)
	}
}

func TestControlledErrorPreservesTypedCauseWithoutRawErrorText(t *testing.T) {
	store := transcriptStore{transcript: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "head-7", Generation: 7}}}
	config := Config{Store: store, RequestControlled: func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
		return seam.ContextRollover{}, seam.TypedError{Code: seam.CodeCommitConflict, UnderlyingCause: seam.UnderlyingCause{Type: "head_changed", Message: "conversation head changed"}}
	}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) { return nil, nil }}
	call := tools.ToolCall{ID: "call-e", Name: ToolName, Arguments: json.RawMessage(`{"action":"controlled","session_summary":"s","handoff":"h","scope":{"sessions":"sessions-db","handoff":"handoff-db"}}`)}
	result, err := Handler(config)(acceptedContext(call.ID), call)
	if err != nil || !result.IsError || !strings.Contains(result.Content, "ERR-COMMIT-CONFLICT") || !strings.Contains(result.Content, "head_changed") ||
		!strings.Contains(result.Content, `"phase":"failed"`) || !strings.Contains(result.Content, "conversation head changed") {
		t.Fatalf("typed cause was lost, leaked, or misrepresented: result=%+v err=%v", result, err)
	}
}

func TestControlledErrorPreservesBoundedTypedValidationMessage(t *testing.T) {
	store := transcriptStore{transcript: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "head-7", Generation: 7}}}
	config := Config{Store: store, RequestControlled: func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
		return seam.ContextRollover{}, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Context rollover needs bounded session and handoff content.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "context_rollover_request"}}
	}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) { return nil, nil }}
	call := tools.ToolCall{ID: "call-v-error", Name: ToolName, Arguments: json.RawMessage(`{"action":"controlled","session_summary":"s","handoff":"h","profile":"prime"}`)}
	result, err := Handler(config)(acceptedContext(call.ID), call)
	if err != nil || !result.IsError || !strings.Contains(result.Content, "Context rollover needs bounded session and handoff content.") || !strings.Contains(result.Content, "context_rollover_request") {
		t.Fatalf("actionable typed validation was lost: result=%+v err=%v", result, err)
	}
	if strings.Contains(result.Content, "rollover request did not return a confirmed result") {
		t.Fatalf("generic uncertainty replaced a known validation error: %s", result.Content)
	}
}

func TestControlledValidationNamesProfileAndScopeRepair(t *testing.T) {
	cases := []struct{ args, want string }{
		{`{"action":"controlled","session_summary":"s","handoff":"h"}`, "requires a known profile"},
		{`{"action":"controlled","session_summary":"s","handoff":"h","scope":{"project":"gormlin"}}`, "must include both sessions and handoff roles"},
		{`{"action":"controlled","session_summary":"s","handoff":"h","profile":"p","scope":{"sessions":" bad "}}`, "scope role sessions"},
	}
	for _, tc := range cases {
		call := tools.ToolCall{ID: "call-v", Name: ToolName, Arguments: json.RawMessage(tc.args)}
		result, err := Handler(Config{Store: transcriptStore{}, RequestControlled: func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
			t.Fatal("invalid payload reached controlled callback")
			return seam.ContextRollover{}, nil
		}, RequestSummarize: func(context.Context, seam.OpaqueID, string) (*seam.ContextCheckpointFact, error) {
			return nil, errors.New("unused")
		}})(acceptedContext(call.ID), call)
		if err != nil || !result.IsError || !strings.Contains(result.Content, tc.want) {
			t.Fatalf("repair guidance missing: want %q result=%+v err=%v", tc.want, result, err)
		}
	}
}
