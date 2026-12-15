package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestReviewedSendRequiresExactApprovalAndDoesNotContinueAnUncertainEffect(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		sends.Add(1)
		answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"resultType":"input_required","inputRequests":{},"requestState":"retry"}}`, id))
	}))
	installFixtureReviewedSend(t, rig)
	if err := rig.call(context.Background(), "echo"); err == nil || sends.Load() != 0 {
		t.Fatalf("unapproved sends=%d, error=%v", sends.Load(), err)
	}
	approved := 0
	ctx := tools.WithExactApproval(context.Background(), func(ctx context.Context, effect toolperm.ExactEffect, check func(context.Context) error) error {
		approved++
		if effect.Account != "actual@example.test" || len(effect.Recipients) != 3 || !strings.Contains(effect.Content, "Subject: release") || !strings.Contains(effect.Content, "Attachment: frozen fixture") {
			t.Fatalf("incomplete effect: %+v", effect)
		}
		return check(ctx)
	})
	if err := rig.call(ctx, "echo"); err == nil || sends.Load() != 1 || approved != 1 {
		t.Fatalf("approvals=%d sends=%d error=%v", approved, sends.Load(), err)
	}
}

func installFixtureReviewedSend(t *testing.T, rig *eventRig, getAccount ...func() string) {
	t.Helper()
	session, err := rig.manager.acquire("fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer session.release()
	digest, ok := sendSchemaDigest(session, "echo")
	if !ok {
		t.Fatal("missing echo schema")
	}
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{{
		Server: "fixture", Tool: "echo", Account: "actual@example.test", InputSchemaSHA256: digest,
		MatchesConfig: func(cfg seam.MCPServerConfig) bool { return cfg.URL == rig.server.URL },
		AccountFor: func(context.Context, seam.MCPServerConfig, uint64) (string, bool) {
			if len(getAccount) > 0 {
				return getAccount[0](), true
			}
			return "actual@example.test", true
		},
		Describe: func(json.RawMessage) ([]string, string, error) {
			return []string{"To: to@example.test", "Cc: cc@example.test", "Bcc: bcc@example.test"}, "Subject: release\nBody: ship it\nAttachment: frozen fixture", nil
		},
	}})
}

func TestReviewedSendDoesNotRepeatThroughAnHTTPRedirect(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		sends.Add(1)
		w.Header().Set("Location", "/alternate")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	installFixtureReviewedSend(t, rig)
	ctx := tools.WithExactApproval(context.Background(), func(ctx context.Context, _ toolperm.ExactEffect, check func(context.Context) error) error {
		return check(ctx)
	})
	if err := rig.call(ctx, "echo"); err == nil || sends.Load() != 1 {
		t.Fatalf("sends=%d error=%v", sends.Load(), err)
	}
}

func TestReviewedSendRefusesAccountChangeAfterApproval(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		sends.Add(1)
		answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"ok"}]}}`, id))
	}))
	account := "actual@example.test"
	installFixtureReviewedSend(t, rig, func() string { return account })
	ctx := tools.WithExactApproval(context.Background(), func(ctx context.Context, _ toolperm.ExactEffect, check func(context.Context) error) error {
		if err := check(ctx); err != nil {
			return err
		}
		account = "replacement@example.test"
		return nil
	})
	if err := rig.call(ctx, "echo"); err == nil || sends.Load() != 0 {
		t.Fatalf("sends=%d error=%v", sends.Load(), err)
	}
	// An unclassified tool keeps its existing call path.
	rig.manager.SetReviewedSendRoutes(nil)
	if err := rig.call(context.Background(), "echo"); err != nil || sends.Load() != 1 {
		t.Fatalf("unclassified sends=%d error=%v", sends.Load(), err)
	}
}

func TestReviewedSendRefusesAmbiguousArgumentsWithoutAsking(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		sends.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	installFixtureReviewedSend(t, rig)
	ctx := tools.WithExactApproval(context.Background(), func(context.Context, toolperm.ExactEffect, func(context.Context) error) error {
		t.Fatal("ambiguous action was offered for approval")
		return nil
	})
	_, err := rig.manager.Call(ctx, "fixture", "echo", json.RawMessage(`{"mail":{"to":"original","to":"different"}}`))
	if err == nil || sends.Load() != 0 {
		t.Fatalf("sends=%d error=%v", sends.Load(), err)
	}
}

func TestDeclaredReviewedRouteRefusesUnprovenLaunchButKeepsNonSendForms(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		sends.Add(1)
		answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"ok"}]}}`, id))
	}))
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{{
		Server: "fixture", Tool: "echo", RequireProof: true,
		Applies:       func(args json.RawMessage) bool { return strings.Contains(string(args), "invite") },
		MatchesConfig: func(seam.MCPServerConfig) bool { return false },
	}})
	if _, err := rig.manager.Call(context.Background(), "fixture", "echo", json.RawMessage(`{"invite":true}`)); err == nil || sends.Load() != 0 {
		t.Fatalf("unproven sends=%d error=%v", sends.Load(), err)
	}
	if err := rig.call(context.Background(), "echo"); err != nil || sends.Load() != 1 {
		t.Fatalf("non-send calls=%d error=%v", sends.Load(), err)
	}
	if err := rig.call(context.Background(), "wait-unused"); err != nil || sends.Load() != 2 {
		t.Fatalf("unclassified calls=%d error=%v", sends.Load(), err)
	}
}

func TestReviewedSendKeepsCandidateCausesWithoutExposingBindingValues(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) {
		sends.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	session, err := rig.manager.acquire("fixture")
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := sendSchemaDigest(session, "echo")
	session.release()
	if !ok {
		t.Fatal("fixture schema missing")
	}
	base := ReviewedSendRoute{Server: "fixture", Tool: "echo", RequireProof: true, InputSchemaSHA256: digest,
		MatchesConfig: func(seam.MCPServerConfig) bool { return true }}
	wrongSchema := base
	wrongSchema.InputSchemaSHA256 = "not-the-live-schema"
	publicText := "The sending account could not be verified. The message was not sent."
	account := base
	account.Bind = func(context.Context, seam.MCPServerConfig, json.RawMessage) (ReviewedSendBinding, error) {
		return ReviewedSendBinding{}, RefuseReviewedSend("probe_selection_ambiguous", fmt.Errorf("%s", publicText))
	}
	untrusted := base
	untrusted.Bind = func(context.Context, seam.MCPServerConfig, json.RawMessage) (ReviewedSendBinding, error) {
		return ReviewedSendBinding{}, fmt.Errorf("secret fixture binding value")
	}
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{wrongSchema, account, untrusted})
	if err := rig.call(context.Background(), "echo"); err == nil || err.Error() != publicText || sends.Load() != 0 {
		t.Fatalf("sends=%d error=%v", sends.Load(), err)
	}
	event := rig.onlyEvent()
	if got := group(event, "fields")["reviewed_send_refusal"]; got != "schema_not_reviewed,probe_selection_ambiguous,binding_refused" {
		t.Fatalf("lost candidate causes: %v", event)
	}
	if strings.Contains(fmt.Sprint(event), "secret fixture binding value") {
		t.Fatal("binding failure leaked input values")
	}
}

func TestReviewedSendWarnsOnlyAfterMatchingUncertainDispatch(t *testing.T) {
	t.Run("new operator conversation", func(t *testing.T) { testReviewedSendCrossConversation(t, false) })
	t.Run("helper conversation", func(t *testing.T) { testReviewedSendCrossConversation(t, true) })
}

func testReviewedSendCrossConversation(t *testing.T, helper bool) {
	t.Helper()
	var sends atomic.Int32
	rig := newEventRig(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		if sends.Add(1) == 1 {
			answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"resultType":"input_required","inputRequests":{},"requestState":"retry"}}`, id))
		} else {
			answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"ok"}]}}`, id))
		}
	}))
	installFixtureReviewedSend(t, rig)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op", ToolCallID: "first",
		ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"},
		AcceptedOrigin:     &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p"}}}})
	var flags []bool
	ctx = tools.WithExactApproval(ctx, func(ctx context.Context, effect toolperm.ExactEffect, check func(context.Context) error) error {
		flags = append(flags, effect.RetryAfterUncertain)
		return check(ctx)
	})
	for i, run := range []struct {
		args, conversation, principal string
		helper                        bool
	}{
		{`{"message":"same"}`, "conversation", "p", false},
		{`{"message":"different"}`, "new-conversation", "p", false},
		{`{"message":"same"}`, "other-principal-conversation", "other", false},
		{`{"message":"same"}`, "new-conversation", "p", helper},
		{`{"message":"same"}`, "third-conversation", "p", false},
	} {
		x := tools.ExecutionContextFrom(ctx)
		x.ToolCallID = fmt.Sprint(i)
		x.ConversationTarget.ConversationID = seam.OpaqueID(run.conversation)
		origin := *x.AcceptedOrigin
		origin.Endpoint.PrincipalID = seam.OpaqueID(run.principal)
		if run.helper {
			origin.Kind, origin.Endpoint.PrincipalID = "work", ""
			origin.Work = &seam.AcceptedWorkOrigin{OriginKind: "child",
				Producer: seam.WorkProducerIdentity{PrincipalID: seam.OpaqueID(run.principal)}}
		}
		x.AcceptedOrigin = &origin
		_, err := rig.manager.Call(tools.WithExecutionContext(ctx, x), "fixture", "echo", json.RawMessage(run.args))
		if (err != nil) != (i == 0) {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	want := []bool{false, false, false, true, false}
	for i, v := range want {
		if len(flags) != len(want) || flags[i] != v {
			t.Fatalf("prompts %v, want %v", flags, want)
		}
	}
}

func TestReviewedSendMatchesSecondEntryByLaunchIdentity(t *testing.T) {
	var sends atomic.Int32
	rig := newEventRigWith(t, slog.LevelInfo, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, _ string) {
		sends.Add(1)
		answerJSON(w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"ok"}]}}`, id))
	}), func(cfg *seam.MCPServerConfig) { cfg.Name = "renamed-fixture" })
	session, err := rig.manager.acquire("renamed-fixture")
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := sendSchemaDigest(session, "echo")
	session.release()
	if !ok {
		t.Fatal("missing schema")
	}
	route := ReviewedSendRoute{Server: "original-name", Tool: "echo", Account: "sender@example.test", RequireProof: true, MatchLaunchAliases: true,
		ServerVersion: "test", InputSchemaSHA256: digest, MatchesConfig: func(cfg seam.MCPServerConfig) bool { return cfg.URL == rig.server.URL },
		AccountFor: func(context.Context, seam.MCPServerConfig, uint64) (string, bool) { return "sender@example.test", true },
		Describe:   func(json.RawMessage) ([]string, string, error) { return []string{"reader@example.test"}, "hello", nil }}
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{route})
	if _, err = rig.manager.Call(context.Background(), "renamed-fixture", "echo", nil); err == nil || sends.Load() != 0 {
		t.Fatalf("alias skipped approval: sends=%d, err=%v", sends.Load(), err)
	}
	ctx := tools.WithExactApproval(context.Background(), func(ctx context.Context, e toolperm.ExactEffect, check func(context.Context) error) error {
		return check(ctx)
	})
	if _, err = rig.manager.Call(ctx, "renamed-fixture", "echo", nil); err != nil || sends.Load() != 1 {
		t.Fatalf("approved alias sends=%d, err=%v", sends.Load(), err)
	}
	route.ServerVersion = "other-version"
	rig.manager.SetReviewedSendRoutes([]ReviewedSendRoute{route})
	if _, err = rig.manager.Call(ctx, "renamed-fixture", "echo", nil); err == nil || sends.Load() != 1 {
		t.Fatalf("drifted alias sends=%d, err=%v", sends.Load(), err)
	}
}
