package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// runCallFace builds a face over these families whose records are JSON lines
// in logs, at debug level so the served record is visible too.
func runCallFace(logs *bytes.Buffer, families ...fakeFamily) *Server {
	face := seam.FaceConfig{ID: "run-face", Enabled: true, Label: testFaceLabel, Families: faceNames(families...)}
	return New(Options{Label: face.Identity(), FaceID: face.ID, Registry: faceRegistry(families...),
		Policy: NewPolicy(face, face.Families), Families: face.Families, Role: testRole,
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Log: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
}

// faceRecord returns the first record with this message.
func faceRecord(t *testing.T, logs *bytes.Buffer, msg string) map[string]any {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("face record is not JSON: %v: %s", err, line)
		}
		if record["msg"] == msg {
			return record
		}
	}
	t.Fatalf("no %q record in: %s", msg, logs.String())
	return nil
}

// countingFamily is a family whose handler counts its runs.
func countingFamily(name string, runs *int) fakeFamily {
	return fakeFamily{name: name, run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		*runs++
		return tools.TextResult("ran " + name), nil
	}}
}

func TestRunCall_AdmittedCallReturnsTheToolResultAndRecordsIt(t *testing.T) {
	var logs bytes.Buffer
	s := runCallFace(&logs, notifyFamily)
	family, result, protoErr := s.runCall(context.Background(), "notify", json.RawMessage(`{"msg":"hi"}`))
	if protoErr != nil || family != "notify" || result.IsError || result.Content != "echo:hi" {
		t.Fatalf("admitted call: family=%q protoErr=%v result=%+v", family, protoErr, result)
	}
	resolved := faceRecord(t, &logs, "tool face permission mode resolved")
	served := faceRecord(t, &logs, "tools/call served")
	for field, want := range map[string]any{"face": testFaceLabel, "family": "notify", "action": "invoke",
		"face_id": "run-face", "module": "palace.toolface.mcp"} {
		if resolved[field] != want {
			t.Errorf("call record %s = %v, want %v: %+v", field, resolved[field], want, resolved)
		}
	}
	if opID, _ := resolved["op_id"].(string); opID == "" || served["op_id"] != opID {
		t.Errorf("records do not share one op_id: resolved=%v served=%v", resolved["op_id"], served["op_id"])
	}
	if served["outcome"] != "ok" || served["blocks"] != float64(1) {
		t.Errorf("served record = %+v", served)
	}
}

// The consolidated palace tool names its action inside "request". The record
// carries that action; the refusal sentence keeps the top-level wording, and
// no other argument value reaches the log.
func TestRunCall_PalaceRecordCarriesTheNestedActionOnly(t *testing.T) {
	var logs bytes.Buffer
	s := runCallFace(&logs, fakeFamily{name: "palace"})
	args := json.RawMessage(`{"area":"memory","request":{"action":"save","memory":{"content":"private-body-text"}}}`)
	if _, result, protoErr := s.runCall(context.Background(), "palace", args); protoErr != nil || result.IsError {
		t.Fatalf("palace call: %v %+v", protoErr, result)
	}
	if record := faceRecord(t, &logs, "tool face permission mode resolved"); record["family"] != "palace" || record["action"] != "save" {
		t.Fatalf("palace record family=%v action=%v, want palace save", record["family"], record["action"])
	}
	s.opts.ReadPermissionTier = nil
	_, refused, _ := s.runCall(context.Background(), "palace", args)
	if want := `ERR-TOOL-TIER-UNAVAILABLE: tool face "test-face" could not read Gormlin's permission mode, so palace invoke was not run.`; refused.Content != want {
		t.Fatalf("refusal = %q, want %q", refused.Content, want)
	}
	if record := faceRecord(t, &logs, "tool face permission mode unavailable"); record["action"] != "save" {
		t.Fatalf("unavailable record action = %v, want save", record["action"])
	}
	if strings.Contains(logs.String(), "private-body-text") || strings.Contains(logs.String(), `"area"`) {
		t.Fatalf("an argument value reached the records: %s", logs.String())
	}
}

func TestRunCall_UnknownNameAndNonObjectArgumentsAreProtocolErrors(t *testing.T) {
	var logs bytes.Buffer
	runs := 0
	s := runCallFace(&logs, countingFamily("notify", &runs))
	family, _, protoErr := s.runCall(context.Background(), "palace_graph", json.RawMessage(`{"action":"context"}`))
	if protoErr == nil || protoErr.Code != jsonrpc.CodeInvalidParams || family != "" {
		t.Fatalf("unknown name: family=%q protoErr=%+v", family, protoErr)
	}
	if want := `unknown tool "palace_graph" on tool face "test-face" — call tools/list for the set this face serves`; protoErr.Message != want {
		t.Fatalf("unknown-name message = %q, want %q", protoErr.Message, want)
	}
	faceRecord(t, &logs, "tools/call refused: no such tool on this face")
	family, _, protoErr = s.runCall(context.Background(), "notify", json.RawMessage(`[1,2]`))
	if protoErr == nil || protoErr.Code != jsonrpc.CodeInvalidParams || family != "notify" ||
		!strings.HasPrefix(protoErr.Message, `arguments for "notify" must be a JSON object: `) {
		t.Fatalf("non-object arguments: family=%q protoErr=%+v", family, protoErr)
	}
	if runs != 0 {
		t.Fatalf("a protocol error ran the family %d times", runs)
	}
}

// A served name outside the role is refused by the registry's role admission:
// an execution error naming the role, exactly as a call through the
// hand-written transport receives it, not a protocol error.
func TestRunCall_NameOutsideTheRoleIsTheRoleDenial(t *testing.T) {
	var logs bytes.Buffer
	alphaRuns, betaRuns := 0, 0
	s := runCallFace(&logs, countingFamily("alpha", &alphaRuns), countingFamily("beta", &betaRuns))
	s.opts.RoleTools = func(_ context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
		return tools.ResolveAdmitted(role, []string{"alpha"}, registry.Definitions())
	}
	_, result, protoErr := s.runCall(context.Background(), "beta", json.RawMessage(`{}`))
	want := "ERR-TOOL-ROLE-DENIED: role agent:prime:main does not grant beta.invoke. Ask Prime to add it to the role's tool list."
	if protoErr != nil || !result.IsError || result.Content != want || betaRuns != 0 {
		t.Fatalf("unadmitted call: protoErr=%v result=%+v runs=%d, want %q", protoErr, result, betaRuns, want)
	}
	if _, admitted, _ := s.runCall(context.Background(), "alpha", nil); admitted.IsError || alphaRuns != 1 {
		t.Fatalf("admitted call: %+v runs=%d", admitted, alphaRuns)
	}
	s.opts.RoleTools = func(context.Context, string, *tools.Registry) (*tools.AdmittedTools, error) {
		return nil, errors.New("agents database unavailable")
	}
	_, result, _ = s.runCall(context.Background(), "alpha", nil)
	want = `ERR-TOOL-ROLE-DENIED: tool face "test-face" could not resolve the tools its role "agent:prime:main" grants, so alpha invoke was not run: agents database unavailable`
	if !result.IsError || result.Content != want || alphaRuns != 1 {
		t.Fatalf("unresolvable role: %+v runs=%d, want %q", result, alphaRuns, want)
	}
}

func TestRunCall_PolicyRefusalNamesTheFace(t *testing.T) {
	s := New(Options{Label: "unconfigured", Registry: faceRegistry(notifyFamily),
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools, Log: slog.New(slog.DiscardHandler)})
	_, result, protoErr := s.runCall(context.Background(), "notify", json.RawMessage(`{"msg":"hi"}`))
	want := `ERR-TOOL-DENIED: tool face "unconfigured" refused "notify": this tool face has no policy configured, so every call is refused. Edit this face's palace.tool_face families to change it.`
	if protoErr != nil || !result.IsError || result.Content != want {
		t.Fatalf("policy refusal: %v %+v, want %q", protoErr, result, want)
	}
}

func TestRunCall_FailingToolIsAnExecutionError(t *testing.T) {
	var logs bytes.Buffer
	s := runCallFace(&logs, fakeFamily{name: "notify", run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.ToolResult{}, errors.New("the query field is required")
	}})
	family, result, protoErr := s.runCall(context.Background(), "notify", nil)
	if protoErr != nil || family != "notify" || !result.IsError || result.Content != "the query field is required" {
		t.Fatalf("failing tool: family=%q protoErr=%v result=%+v", family, protoErr, result)
	}
}

// panickingAuthority panics inside Registry.Run's own synchronous admission,
// where only the face's guard can catch it.
type panickingAuthority struct{}

func (panickingAuthority) Evaluate(toolperm.Request) toolperm.Verdict { panic("authority exploded") }
func (panickingAuthority) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	return toolperm.Decision{}, nil
}

func TestRunCall_PanicsBecomeExecutionErrors(t *testing.T) {
	var logs bytes.Buffer
	s := runCallFace(&logs, fakeFamily{name: "notify", run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		panic("nil map write")
	}})
	_, result, protoErr := s.runCall(context.Background(), "notify", nil)
	if protoErr != nil || !result.IsError || !strings.Contains(result.Content, "panicked") {
		t.Fatalf("handler panic: %v %+v", protoErr, result)
	}

	logs.Reset()
	s = runCallFace(&logs, notifyFamily)
	s.opts.Registry.SetPermissions(panickingAuthority{}, nil)
	_, result, protoErr = s.runCall(context.Background(), "notify", nil)
	if protoErr != nil || !result.IsError || result.Content != `tool "notify" panicked: authority exploded` {
		t.Fatalf("panic under Run: %v %+v", protoErr, result)
	}
	if record := faceRecord(t, &logs, "tool panicked under the face"); record["op_id"] == nil || record["face"] != testFaceLabel {
		t.Fatalf("panic record lacks the call's identity: %+v", record)
	}
}
