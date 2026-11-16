// Gormlin-native; nothing ported.
//
// face_mcp_tools.go keeps the SDK server's tool set equal to what this face
// advertises right now — the role's admitted, model-facing definitions with
// their descriptions whole and their schemas verbatim (advertised,
// tools_list.go) — and is the one handler every tools/call reaches. The role is
// re-read on every list and call, so an edit to it reaches the next request;
// while a client listens, the role watch (face_mcp_watch.go) reconciles without
// waiting for a request, and a families edit reconciles at once
// (face_families.go). When the set changes, the SDK tells every client holding a
// subscriptions/listen stream.
package toolface

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// toolSet is what the SDK server currently serves: each name with the
// description and schema it was added with, so an edit in place is seen.
type toolSet struct {
	// reconcile serializes whole reconciles, read and apply together, so a
	// reconcile that read the role or the families earlier can never apply
	// after one that read them later.
	reconcile sync.Mutex
	mu        sync.Mutex
	served    map[string]string
}

// What made a reconcile read the role. A request reconciles under its own
// method name (tools/list, tools/call).
const (
	triggerWatch        = "watch"
	triggerFamiliesEdit = "families_edit"
)

// reconcileTools makes the SDK server's tool set equal advertised(ctx): new
// names are added, edited ones replaced, vanished ones removed, and a change is
// one receipt naming what moved and what triggered the read. A failure is
// advertised's own error (a *jsonrpc.Error), leaves the set as it was, and is
// recorded by the caller.
func (s *Server) reconcileTools(ctx context.Context, trigger string) error {
	s.toolSet.reconcile.Lock()
	defer s.toolSet.reconcile.Unlock()
	definitions, err := s.advertised(ctx)
	if err != nil {
		return err
	}
	s.toolSet.mu.Lock()
	defer s.toolSet.mu.Unlock()
	want := make(map[string]string, len(definitions))
	var added, changed, removed []string
	for _, def := range definitions {
		fingerprint := def.Description + "\x00" + string(def.InputSchema)
		previous, served := s.toolSet.served[def.Name]
		if served && previous == fingerprint {
			want[def.Name] = fingerprint
			continue
		}
		if !s.addTool(def) {
			continue
		}
		want[def.Name] = fingerprint
		if served {
			changed = append(changed, def.Name)
		} else {
			added = append(added, def.Name)
		}
	}
	for name := range s.toolSet.served {
		if _, kept := want[name]; !kept {
			removed = append(removed, name)
		}
	}
	if len(removed) > 0 {
		slices.Sort(removed)
		s.mcp.RemoveTools(removed...)
	}
	s.toolSet.served = want
	if len(added)+len(changed)+len(removed) > 0 {
		s.log().Info("tool face tool set reconciled", "receipt", true, "role", s.opts.Role, "trigger", trigger,
			"added", added, "changed", changed, "removed", removed, "tools", len(want))
	}
	return nil
}

// addTool hands one definition to the SDK server. The SDK panics on a
// definition it cannot serve (for one, a malformed x-mcp-header annotation);
// such a tool is dropped loudly and counted, exactly like a schema
// servableDefinitions refused, and the rest of the set is still served.
func (s *Server) addTool(def tools.ToolDefinition) (added bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			total := s.drops.Add(1)
			s.log().Warn("tool dropped from tools/list: the MCP server refused its definition", "receipt", true,
				"effect", "tool_not_offered", "tool", def.Name, "cause", fmt.Sprint(recovered),
				"schema_bytes", len(def.InputSchema), "schema_drops_total", total)
			added = false
		}
	}()
	s.mcp.AddTool(&mcp.Tool{Name: def.Name, Description: def.Description, InputSchema: def.InputSchema}, s.callTool)
	return true
}

// isAdvertised reports whether the SDK server currently serves name.
func (s *Server) isAdvertised(name string) bool {
	s.toolSet.mu.Lock()
	defer s.toolSet.mu.Unlock()
	_, ok := s.toolSet.served[name]
	return ok
}

// callTool is the handler for every tools/call, advertised or not: the call's
// context is joined to the HTTP request that carried it (face_cancel_bridge.go),
// then the face's call pipeline runs (runCall), then the result is mapped onto
// MCP content (sdkCallResult). A protocol error from the pipeline goes back as
// the JSON-RPC error; everything else, refusals included, is a result.
func (s *Server) callTool(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if req.Params == nil {
		return nil, invalidParams(fmt.Sprintf("tools/call on tool face %q carried no params", s.opts.Label))
	}
	call := s.bridge.bind(ctx, requestHeader(req))
	defer call.release()
	family, result, protoErr := s.runCall(call.ctx, req.Params.Name, req.Params.Arguments)
	if call.ctx.Err() != nil {
		s.logCancelled(call, statedProtocol(req), req.Params.Name)
	}
	if protoErr != nil {
		return nil, protoErr
	}
	return s.sdkCallResult(family, result)
}
