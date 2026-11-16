package mcpclient

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A server is told one root: the workspace folder the agent's file tools are
// confined to for the conversation whose tool call it is serving (the
// operation's captured workspace root). It is never told any other path; with
// no workspace folder the list is empty.
//
// A server on a protocol before input rounds keeps the last list it was given,
// so it is told when that changes: when a call from a conversation with a
// different folder starts, or when the folder of conversations that pin none
// changes. A server on input rounds is asked per call and needs no notice.

type rootsState struct {
	// announcing serializes one change of the announced list at a time.
	announcing sync.Mutex
	mu         sync.Mutex
	// announced is the folder this server was last told; def is the folder of
	// a conversation that pins none, announced when no call has said otherwise.
	announced, def string
}

func rootList(path string) []*mcp.Root {
	if strings.TrimSpace(path) == "" {
		return []*mcp.Root{}
	}
	return []*mcp.Root{{URI: fileURI(path), Name: filepath.Base(filepath.Clean(path))}}
}

// fileURI is the file URI of an absolute local path, drive letters and UNC
// shares included.
func fileURI(path string) string {
	clean := filepath.ToSlash(filepath.Clean(path))
	if strings.HasPrefix(clean, "//") {
		host, rest, _ := strings.Cut(strings.TrimPrefix(clean, "//"), "/")
		return (&url.URL{Scheme: "file", Host: host, Path: "/" + rest}).String()
	}
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return (&url.URL{Scheme: "file", Path: clean}).String()
}

// answerRootsRequest answers a roots/list the server sends as its own request:
// the folder of the call it was sent for; with no call in flight, the folder
// the server was last told; with calls from several conversations and nothing
// on the wire saying which, the folder they share, or a refusal.
func (r *serverRequests) answerRootsRequest(ctx context.Context, meta mcp.Meta) (mcp.Result, error) {
	corr, release, cause := r.calls.correlate(ctx, meta)
	defer release()
	receipt := r.serverReceipt("roots", corr, meta)
	workspace, inFlight, shared := r.calls.sharedWorkspace()
	source := "tool_call"
	switch {
	case corr != nil:
		workspace = corr.workspace
	case cause == "no_tool_call_in_flight":
		r.roots.mu.Lock()
		workspace, source = r.roots.announced, "last_announced"
		r.roots.mu.Unlock()
	case !shared:
		sentence := r.calls.refuseUnrelated("asked for its folders")
		receipt.finish("refused", "unrelated_request_during_several_conversations", "calls_in_flight", inFlight)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: sentence}
	}
	roots := rootList(workspace)
	receipt.finish("answered", "", "root_count", len(roots), "source", source, "calls_in_flight", inFlight)
	return &mcp.ListRootsResult{Roots: roots}, nil
}

// rootsInRound answers a roots input request carried in the call's result.
func (r *serverRequests) rootsInRound(corr *correlation, inputRequestID string) *mcp.ListRootsResult {
	receipt := r.receipt("roots", inputRequestID, corr, "input_round")
	roots := rootList(corr.workspace)
	receipt.finish("answered", "", "root_count", len(roots), "source", "tool_call")
	return &mcp.ListRootsResult{Roots: roots}
}

// announceForCall runs before a call is sent; the call is already tracked,
// so a roots request the notice prompts is answered with its folder.
func (r *serverRequests) announceForCall(call *trackedCall) {
	r.announce(call.execution.WorkspaceRoot, "tool_call_workspace", string(call.execution.OperationID))
}

func (r *serverRequests) defaultRootChanged(path string) {
	r.roots.mu.Lock()
	previous := r.roots.def
	r.roots.def = path
	followsDefault := r.roots.announced == previous
	r.roots.mu.Unlock()
	if followsDefault {
		r.announce(path, "default_workspace_changed", "")
	}
}

func (r *serverRequests) announce(path, reason, operation string) {
	if r.client == nil || r.inputRounds.Load() {
		return
	}
	r.roots.announcing.Lock()
	defer r.roots.announcing.Unlock()
	r.roots.mu.Lock()
	previous := r.roots.announced
	r.roots.announced = path
	r.roots.mu.Unlock()
	if previous == path {
		return
	}
	// The SDK sends notifications/roots/list_changed for each change.
	if previous != "" {
		r.client.RemoveRoots(fileURI(previous))
	}
	if roots := rootList(path); len(roots) > 0 {
		r.client.AddRoots(roots...)
	}
	r.log.Info("mcp client roots changed", "module", "mcp.client", "receipt", true, "server", r.server,
		"generation", r.generation, "operation_id", operation, "reason", reason, "root_count", len(rootList(path)),
		"effect", "the server was sent notifications/roots/list_changed")
}
