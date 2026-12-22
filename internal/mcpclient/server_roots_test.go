package mcpclient

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func rootsReport(roots *mcp.ListRootsResult) string {
	uris := make([]string, 0, len(roots.Roots))
	for _, root := range roots.Roots {
		uris = append(uris, root.URI)
	}
	return strings.Join(uris, ",")
}

// rootsTools has "folders", which asks for the roots and reports them, and
// "two_rounds", which asks for the roots, then a confirmation, then answers.
func rootsTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "folders"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		response, ok := req.Params.InputResponses["roots"]
		if !ok {
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"roots": &mcp.ListRootsParams{}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "roots=" + rootsReport(response.(*mcp.ListRootsResult))}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "two_rounds"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		switch req.Params.RequestState {
		case "":
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"roots": &mcp.ListRootsParams{}}, RequestState: "after-roots"}, nil, nil
		case "after-roots":
			folder := rootsReport(req.Params.InputResponses["roots"].(*mcp.ListRootsResult))
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"confirm": &mcp.ElicitParams{Message: "Index " + folder + "?"}},
				RequestState: "after-confirm:" + folder}, nil, nil
		default:
			answer := req.Params.InputResponses["confirm"].(*mcp.ElicitResult)
			line := fmt.Sprintf("%s folder=%s", answer.Action, strings.TrimPrefix(req.Params.RequestState, "after-confirm:"))
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: line}}}, nil, nil
		}
	})
}

func TestRootsAnswerTheCallingConversationsWorkspace(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			boot, workspace := t.TempDir(), t.TempDir()
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: rootsTools}, boot)
			outcome := waitCall(t, h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", workspace), "folders"))
			if outcome.err != nil || text(outcome.result) != "roots="+fileURI(workspace) {
				t.Fatalf("roots seen by the server = %q, %v; want %s", text(outcome.result), outcome.err, fileURI(workspace))
			}
			outcome = waitCall(t, h.callAsync(callContext(context.Background(), "conversation-2", "operation-2", "tool-call-2", ""), "folders"))
			if outcome.err != nil || text(outcome.result) != "roots=" {
				t.Fatalf("a conversation with no workspace gave roots %q, %v; want none", text(outcome.result), outcome.err)
			}
			if lines := h.log.lines("kind=roots", "outcome=answered", "root_count=1", "operation_id=operation-1"); len(lines) != 1 {
				t.Fatalf("roots receipt = %v", h.log.lines("kind=roots"))
			}
			if lines := h.log.lines("kind=roots", workspace); len(lines) != 0 {
				t.Fatalf("a path reached an INFO receipt: %v", lines)
			}
			h.receipts()
		})
	}
}

func TestLegacyServerIsToldWhenTheWorkspaceChanges(t *testing.T) {
	var changes atomic.Int32
	boot, workspace := t.TempDir(), t.TempDir()
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, tools: rootsTools, options: &mcp.ServerOptions{
		RootsListChangedHandler: func(context.Context, *mcp.RootsListChangedRequest) { changes.Add(1) }}}, boot)
	for session := range h.server.Sessions() {
		roots, err := session.ListRoots(context.Background(), nil)
		if err != nil || rootsReport(roots) != fileURI(boot) {
			t.Fatalf("roots outside a call = %v, %v; want the default workspace %s", roots, err, fileURI(boot))
		}
	}
	if outcome := waitCall(t, h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", workspace), "folders")); outcome.err != nil {
		t.Fatal(outcome.err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for changes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if changes.Load() == 0 || len(h.log.lines("roots changed", "reason=tool_call_workspace", "operation_id=operation-1")) != 1 {
		t.Fatalf("roots changes seen by the server = %d; receipts %v", changes.Load(), h.log.lines("roots changed"))
	}
	h.manager.SetWorkspaceRoots(boot, t.TempDir())
	// The conversation's own session follows its folder. The server's own
	// connection, which never served a call, follows the default.
	if len(h.log.lines("roots changed", "reason=default_workspace_changed", "session_conversation=conversation-1")) != 0 {
		t.Fatal("a server following a conversation's own folder was moved by the default")
	}
	h.receipts()
}

func TestInputRoundsContinueUntilComplete(t *testing.T) {
	workspace := t.TempDir()
	h := newHarness(t, fakeServerSetup{versions: []string{modernProtocol}, tools: rootsTools}, "")
	done := h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", workspace), "two_rounds")
	q := h.answerNext(func(q askuser.Question) askuser.Answer {
		return askuser.Answer{QuestionID: q.ID, CommandID: "yes", Outcome: askuser.OutcomeSubmitted}
	})
	if q.Question != "Index "+fileURI(workspace)+"?" || len(q.Form) != 0 {
		t.Fatalf("second-round question = %+v", q)
	}
	outcome := waitCall(t, done)
	if outcome.err != nil || text(outcome.result) != "accept folder="+fileURI(workspace) {
		t.Fatalf("call = %q, %v", text(outcome.result), outcome.err)
	}
	if lines := h.log.lines("unit.end", "unit_kind=mcp.call", "outcome=completed", "counts.input_rounds=3"); len(lines) != 1 {
		t.Fatalf("call event = %v", h.log.lines("unit_kind=mcp.call"))
	}
	h.receipts()
}
