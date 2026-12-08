package codex

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type compactResumeEndpoint struct {
	methods     []string
	params      []any
	resumeError error
}

func (e *compactResumeEndpoint) Do(_ context.Context, method string, params any, out any) error {
	e.methods = append(e.methods, method)
	e.params = append(e.params, params)
	if method == appserver.MethodThreadResume && e.resumeError != nil {
		return e.resumeError
	}
	var raw json.RawMessage
	switch method {
	case appserver.MethodThreadResume:
		raw = json.RawMessage(`{"thread":{"id":"source-thread"}}`)
	case appserver.MethodThreadRead:
		raw = json.RawMessage(`{"thread":{"id":"source-thread","historyMode":"legacy","status":{"type":"idle"},"turns":[{"id":"source-tip","status":"completed","completedAt":123}]}}`)
	case appserver.MethodThreadSettingsUpdate:
	default:
		return nil
	}
	if target, ok := out.(*json.RawMessage); ok {
		*target = raw
	}
	return nil
}

func TestColdCompactionResumeFailureSelectsImportWithoutCompact(t *testing.T) {
	prior := seam.ContinuationDecision{Mode: seam.ContinuationResume, SourceHead: "head", SourceGeneration: 3,
		Session: &seam.ProviderSession{ProviderSessionID: "source-thread", ProviderTurnID: "source-tip"}}
	importDecision := prior
	importDecision.Mode, importDecision.Session = seam.ContinuationImport, nil
	authorized := false
	req := seam.DispatchRequest{PermissionTier: testFullTier, Continuation: &seam.ContinuationControl{Decision: prior,
		Authorize: func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			if remote.Failure != "thread_resume_failed" {
				t.Fatalf("resume refusal was not sent to classifier: %#v", remote)
			}
			authorized = true
			return importDecision, nil
		},
	}}
	endpoint := &compactResumeEndpoint{resumeError: errors.New("cold load refused")}
	effective, ready, err := qualifyColdCompactionSession(context.Background(), req, *prior.Session, endpoint, nil)
	if err != nil || ready || !authorized || effective.Mode != seam.ContinuationImport || effective.Session != nil {
		t.Fatalf("resume-refusal fallback=(%#v,%v,%v), authorized=%v", effective, ready, err, authorized)
	}
	if len(endpoint.methods) != 1 || endpoint.methods[0] != appserver.MethodThreadResume {
		t.Fatalf("resume refusal reached additional provider methods: %v", endpoint.methods)
	}
}
func (*compactResumeEndpoint) Notifications() <-chan managedprocess.Event { return nil }
func (*compactResumeEndpoint) Done() <-chan struct{}                      { return nil }
func (*compactResumeEndpoint) Failure() error                             { return nil }
func (*compactResumeEndpoint) PID() int                                   { return 1 }
func (*compactResumeEndpoint) Affinity() seam.NativeHomeAffinity          { return seam.NativeHomeAffinity{} }
func (*compactResumeEndpoint) Close() error                               { return nil }

func TestColdCompactionLoadsAndRequalifiesExactSourceBeforeIssue(t *testing.T) {
	decision := seam.ContinuationDecision{Mode: seam.ContinuationResume, SourceHead: "head", SourceGeneration: 3,
		SourceReceipt: "receipt", Session: &seam.ProviderSession{ProviderSessionID: "source-thread", ProviderTurnID: "source-tip"}}
	var authorizations int
	tools := &seam.HostToolControl{Definitions: []seam.ToolDefinition{{Name: "accepted_tool", Description: "accepted",
		InputSchema: json.RawMessage(`{"type":"object"}`)}}}
	req := seam.DispatchRequest{PermissionTier: testFullTier, Binding: seam.BindingCoordinate{VendorModelID: "model"}, HostTools: tools, Continuation: &seam.ContinuationControl{
		Decision: decision,
		Authorize: func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			authorizations++
			if remote.Failure != "" || remote.ThreadID != "source-thread" || remote.TurnID != "source-tip" {
				t.Fatalf("compaction reused invalid remote evidence: %#v", remote)
			}
			return decision, nil
		},
	}}
	endpoint := &compactResumeEndpoint{}
	effective, ready, err := qualifyColdCompactionSession(context.Background(), req, *decision.Session, endpoint, nil)
	if err != nil || !ready || effective.Session == nil || authorizations != 2 {
		t.Fatalf("cold source qualification=(%#v,%v,%v), authorizations=%d", effective, ready, err, authorizations)
	}
	// Each legacy tip read is a turnless read naming the history mode, then a full one.
	want := []string{appserver.MethodThreadResume, appserver.MethodThreadRead, appserver.MethodThreadRead, appserver.MethodThreadSettingsUpdate, appserver.MethodThreadRead, appserver.MethodThreadRead}
	if len(endpoint.methods) != len(want) {
		t.Fatalf("cold-load method sequence=%v", endpoint.methods)
	}
	for i := range want {
		if endpoint.methods[i] != want[i] {
			t.Fatalf("cold-load method sequence=%v, want %v", endpoint.methods, want)
		}
	}
	resumeParams, ok := endpoint.params[0].(map[string]any)
	if !ok {
		t.Fatalf("resume params type=%T", endpoint.params[0])
	}
	if _, present := resumeParams["dynamicTools"]; present {
		t.Fatalf("unsupported dynamicTools sent on thread/resume: %#v", resumeParams)
	}
	if len(req.HostTools.Definitions) != 1 || req.HostTools.Definitions[0].Name != "accepted_tool" {
		t.Fatal("resuming the stored thread changed the accepted per-dispatch tool authority")
	}
}
