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
