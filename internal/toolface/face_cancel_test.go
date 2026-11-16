package toolface

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// parkingFamily blocks until its call's context ends and reports both edges.
func parkingFamily(entered, ended chan struct{}) fakeFamily {
	return fakeFamily{name: "park", run: func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
		entered <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return tools.ToolResult{}, ctx.Err()
	}}
}

func within(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

func eventually(t *testing.T, condition func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startCall begins one tools/call of tool in the given era and returns the
// function that abandons it the way that era's client does: the SDK client
// cancels its context (which ends its POST; a legacy SDK client also sends
// notifications/cancelled on a separate POST), and a raw client drops the POST.
func startCall(t *testing.T, address, era, tool string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	switch era {
	case "raw-legacy":
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address+"/",
			strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"`+tool+`","arguments":{}}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", defaultAccept)
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		go func() {
			if resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}}).Do(req); err == nil {
				resp.Body.Close()
			}
		}()
	default:
		version := ""
		if era == "sdk-legacy" {
			version = "2025-06-18"
		}
		session := connect(t, address, version, nil, newRecorder())
		go func() { _, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{}}) }()
	}
	return cancel
}

// (d) A call parked in its tool ends when its client gives up, in both eras:
// through the SDK's request cancellation for a current-revision client and
// through the face's cancel bridge for a 2025-06-18 one; each leaves a receipt.
func TestCancel_ClientGivingUpEndsTheCall(t *testing.T) {
	for _, test := range []struct{ era, wantEra, mechanism string }{
		{"sdk-current", "current", "sdk_request_cancellation"},
		{"sdk-legacy", "legacy", "face_cancel_bridge"},
		{"raw-legacy", "legacy", "face_cancel_bridge"},
	} {
		t.Run(test.era, func(t *testing.T) {
			logs := &syncBuffer{}
			entered, ended := make(chan struct{}, 4), make(chan struct{}, 4)
			s := runCallFaceWithLog(logs, parkingFamily(entered, ended))
			listening := startFace(t, s)
			abandon := startCall(t, listening.Address, test.era, "park")
			within(t, entered, "the call never reached the tool")
			abandon()
			within(t, ended, "giving up did not cancel the parked call")
			record := logs.waitRecord(t, "tools/call cancelled", map[string]any{"tool": "park", "era": test.wantEra,
				"how": "client_closed_request", "mechanism": test.mechanism, "receipt": true})
			t.Logf("%s: %v", test.era, record)
		})
	}
}

// askThrough answers every call with Ask and raises the card through the real
// permission authority and question service.
type askThrough struct{ authority *toolperm.Authority }

func (a askThrough) Evaluate(toolperm.Request) toolperm.Verdict {
	return toolperm.Verdict{Outcome: toolperm.Ask, Source: "default", Reason: "this call needs the operator",
		GrantSubject: "notify.invoke", GrantScope: "*"}
}

func (a askThrough) Ask(ctx context.Context, req toolperm.Request, v toolperm.Verdict, intro string) (toolperm.Decision, error) {
	return a.authority.Ask(ctx, req, v, intro)
}

type refusingConfig struct{}

func (refusingConfig) ReadConfig(context.Context) (seam.ConfigView, error) {
	return seam.ConfigView{}, errors.New("settings are not used by this test")
}

func (refusingConfig) ApplyConfig(context.Context, seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	return seam.ConfigApplyReceipt{}, errors.New("settings are not used by this test")
}

// (d) A call parked on an Ask card in the role's main conversation withdraws
// its card when the client gives up, in both eras, and the tool never runs.
func TestCancel_AskCardIsWithdrawn(t *testing.T) {
	for _, era := range []string{"raw-legacy", "sdk-current"} {
		t.Run(era, func(t *testing.T) {
			logs, authLogs := &syncBuffer{}, &syncBuffer{}
			questions := askuser.New()
			authority, err := toolperm.New(toolperm.Deps{Questions: questions, Config: refusingConfig{}, Log: authLogs.logger(),
				Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{}, 1 }})
			if err != nil {
				t.Fatal(err)
			}
			perms := NewFacePermissions()
			perms.Install(askThrough{authority}, nil, func(_ context.Context, role string) (seam.OpaqueID, error) {
				return seam.OpaqueID("main-of-" + role), nil
			})
			var runs atomic.Int32
			guarded := fakeFamily{name: "guarded", run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
				runs.Add(1)
				return tools.TextResult("ran"), nil
			}}
			s := runCallFaceWithLog(logs, guarded)
			s.opts.Permissions = perms
			s.opts.Registry.SetPermissions(perms, perms.Risk)
			listening := startFace(t, s)

			abandon := startCall(t, listening.Address, era, "guarded")
			eventually(t, func() bool { return len(questions.Pending()) == 1 }, "the Ask card was never raised")
			card := questions.Pending()[0]
			if card.ConversationID != seam.OpaqueID("main-of-"+testRole) {
				t.Fatalf("card raised in %q", card.ConversationID)
			}
			abandon()
			eventually(t, func() bool { return len(questions.Pending()) == 0 }, "the Ask card stayed up after the client gave up")
			logs.waitRecord(t, "tools/call cancelled", map[string]any{"tool": "guarded", "how": "client_closed_request"})
			asked := authLogs.waitRecord(t, "tool permission asked", map[string]any{"outcome": "interrupted"})
			if runs.Load() != 0 {
				t.Fatalf("the guarded tool ran %d times", runs.Load())
			}
			t.Logf("%s: card %s withdrawn; permission receipt %v", era, card.ID, asked)
		})
	}
}
