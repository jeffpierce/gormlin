package toolface

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const roleFailureMsg = "tool face could not resolve its role's tools"

func roleFailures(logs *syncBuffer, trigger string) int {
	count := 0
	for _, record := range logs.records(roleFailureMsg) {
		if record["trigger"] == trigger {
			count++
		}
	}
	return count
}

// A role that cannot be read leaves exactly one record per list and per call,
// with its cause, and the watch records it once per distinct cause however many
// times it ticks, then says when the role is readable again.
func TestRoleFailure_OneRecordPerRequestAndPerCause(t *testing.T) {
	ctx := context.Background()
	logs, role := &syncBuffer{}, &watchedRole{}
	var down atomic.Bool
	down.Store(true)
	s := newWatchedFace(logs, role, true)
	s.opts.RoleTools = func(ctx context.Context, name string, registry *tools.Registry) (*tools.AdmittedTools, error) {
		if down.Load() {
			return nil, errors.New("agents database unavailable")
		}
		return role.roleTools(ctx, name, registry)
	}
	listening := startFace(t, s)

	legacy := connect(t, listening.Address, "2025-06-18", nil, newRecorder())
	refused, err := legacy.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: map[string]any{"msg": "hi"}})
	if err != nil || !refused.IsError {
		t.Fatalf("a call with an unreadable role: %v %+v", err, refused)
	}
	if got := roleFailures(logs, methodToolsCall); got != 1 {
		t.Fatalf("one tools/call left %d role-failure records, want 1:\n%s", got, logs.String())
	}
	if _, err := legacy.ListTools(ctx, nil); err == nil {
		t.Fatal("a list with an unreadable role succeeded")
	}
	if got := roleFailures(logs, methodToolsList); got != 1 {
		t.Fatalf("one tools/list left %d role-failure records, want 1", got)
	}
	record := logs.waitRecord(t, roleFailureMsg, map[string]any{"trigger": methodToolsCall, "receipt": true, "level": "ERROR",
		"cause": "agents database unavailable", "role": testRole})

	connect(t, listening.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {}}, newRecorder())
	eventually(t, func() bool { return s.watch.reads.Load() >= 10 }, "the watch did not keep ticking on a failing role")
	if got := roleFailures(logs, triggerWatch); got != 1 {
		t.Fatalf("ten watch ticks on one failing cause left %d records, want 1", got)
	}
	down.Store(false)
	recovered := logs.waitRecord(t, "tool face role readable again", map[string]any{"trigger": triggerWatch, "receipt": true,
		"previous_cause": "tool face could not resolve the tools its role grants: agents database unavailable"})
	t.Logf("call record %v; watch ticks %d with one record; recovery %v", record, s.watch.reads.Load(), recovered)
}

// A request with no Mcp-Protocol-Version header states no version. The face
// records "not stated" and era legacy rather than the SDK's 2025-03-26
// assumption; a request that states its version is recorded with it.
func TestClientReceipt_HeaderlessRequestStatesNoProtocol(t *testing.T) {
	logs := &syncBuffer{}
	s := runCallFaceWithLog(logs, notifyFamily)
	listening := startFace(t, s)
	status, _, body := rawPost(t, listening.Address, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if status != 200 {
		t.Fatalf("header-less tools/list: %d %s", status, body)
	}
	unstated := logs.waitRecord(t, "tool face client seen", map[string]any{"method": methodToolsList,
		"protocol": protocolNotStated, "era": "legacy", "client": "unnamed"})
	status, _, body = rawPost(t, listening.Address, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		map[string]string{"Mcp-Protocol-Version": "2025-06-18"})
	if status != 200 {
		t.Fatalf("2025-06-18 tools/list: %d %s", status, body)
	}
	stated := logs.waitRecord(t, "tool face client seen", map[string]any{"method": methodToolsList,
		"protocol": "2025-06-18", "era": "legacy"})
	for _, record := range logs.records("mcp request") {
		if record["protocol"] == "2025-03-26" {
			t.Fatalf("a request was recorded under the SDK's assumed version: %v", record)
		}
	}
	t.Logf("header-less: %v; stated: %v", unstated, stated)
}
