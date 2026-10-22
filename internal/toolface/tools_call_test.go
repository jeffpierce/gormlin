// ported from gormlin-app internal/mcp/server/tools_call_test.go and
// internal/mcp/server/tools_call_surface_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the quarry's Identity-stamp rows asserted on
// tools.AgentName(ctx) (its default-database seam); W's face stamps
// tools.Origin{Kind: tool-face, ID: label} instead, so those two rows assert on
// the Origin the dispatch context actually carries — the same question ("does
// the face's own identity reach the tool?") against W's identity seam. The
// surface file's VisibleBrowser rows are not carried: no browser family is
// exposed through a face in v1, so the quarry's interactive-chat tag has no
// W equivalent to assert; its actual subject, "the face's stamp reaches the
// tool's ctx and nothing else does", is what the Origin rows below check.
// divergences: R26 no caller-supplied identity is accepted and no face borrows
// another face's or the local GUI's origin, which the wrong-label row pins.
// Dropped quarry rows: TestToolsCall_DirectFSReadPDFUsesDeterministicPDFX (an
// fs-family concern, and no fs family is exposed through a face in v1) and the
// two VisibleBrowser rows named above.
package toolface

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// TestToolsCall_ArgumentsAndFaceIdentity verifies arguments reach the handler
// verbatim and the face's own identity lands on ctx — the exact seam
// tools.AllowToolFace reads, and the one the quarry got wrong by sharing one
// pseudo-agent identity across every face.
func TestToolsCall_ArgumentsAndFaceIdentity(t *testing.T) {
	var gotOrigin tools.Origin
	var gotArguments string
	s := newTestServer(fakeFamily{
		name: "notify",
		run: func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
			gotOrigin = tools.OriginFromContext(ctx)
			gotArguments = string(call.Arguments)
			return tools.TextResult(`{"ok":true}`), nil
		},
	})

	result := callResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"notify","arguments":{"query":"hi","limit":3}}}`))

	if gotOrigin.Kind != seam.FaceOriginKind || gotOrigin.ID != testFaceLabel {
		t.Errorf("face identity not stamped into ctx: got %+v, want {Kind:%q ID:%q}", gotOrigin, seam.FaceOriginKind, testFaceLabel)
	}
	if !strings.Contains(gotArguments, `"query":"hi"`) || !strings.Contains(gotArguments, `"limit":3`) {
		t.Errorf("arguments mangled on the way to the handler: %s", gotArguments)
	}
	if result.IsError {
		t.Error("successful call marked isError")
	}
	if len(result.Content) != 1 || result.Content[0].Type != "text" || *result.Content[0].Text != `{"ok":true}` {
		t.Errorf("text result not mapped to a text block: %+v", result.Content)
	}
	if string(result.Meta) == "" {
		t.Error("result is not marked untrusted data")
	}
}

// TestToolsCall_ErrorTaxonomy: an unknown tool and bad arguments are PROTOCOL
// errors; a tool that runs and fails is an EXECUTION error (isError:true)
// carrying the owner's own message for the caller to read and correct.
func TestToolsCall_ErrorTaxonomy(t *testing.T) {
	s := newTestServer(fakeFamily{
		name: "notify",
		run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			return tools.ToolResult{}, errors.New("the query field is required")
		},
	})

	if resp := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`); resp.Error == nil || resp.Error.Code != codeInvalidParams {
		t.Errorf("unknown tool should be a protocol error, got %+v", resp)
	}
	if resp := handle(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notify","arguments":[1,2]}}`); resp.Error == nil || resp.Error.Code != codeInvalidParams {
		t.Errorf("non-object arguments should be a protocol error, got %+v", resp)
	}

	result := callResult(t, handle(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"notify"}}`))
	if !result.IsError {
		t.Fatal("execution failure not marked isError")
	}
	if len(result.Content) != 1 || *result.Content[0].Text != "the query field is required" {
		t.Errorf("owner's own error message not surfaced: %+v", result.Content)
	}
}

// TestToolsCall_PanicBecomesExecutionError: a panicking tool must not tear down
// the handler goroutine and the client's connection with it; it degrades to
// isError on that one call.
func TestToolsCall_PanicBecomesExecutionError(t *testing.T) {
	s := newTestServer(fakeFamily{
		name: "notify",
		run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			panic("nil map write")
		},
	})
	result := callResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"notify"}}`))
	if !result.IsError {
		t.Fatal("panic not converted to execution error")
	}
}

// The registry mounted for this face determines which tools exist on it.
// An unmounted name is a protocol error that identifies the face and points
// the caller to tools/list.
func TestToolsCall_UnmountedFamilyIsUnknownAndNamesTheFace(t *testing.T) {
	exposed := fakeFamily{name: "palace_memory"}
	face := seam.FaceConfig{Enabled: true, Label: "memory-only-face", Families: []string{exposed.name}}
	s := New(Options{
		Label:    face.Identity(),
		Registry: faceRegistry(exposed),
		Policy:   NewPolicy(face, face.Families),
		Families: face.Families,
	})

	response := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_graph","arguments":{"action":"context"}}}`)
	if response.Error == nil || response.Error.Code != codeInvalidParams {
		t.Fatalf("an unmounted family must be unknown, got %+v", response)
	}
	if !strings.Contains(response.Error.Message, "memory-only-face") {
		t.Errorf("unknown-tool error does not name the face: %q", response.Error.Message)
	}
	if !strings.Contains(response.Error.Message, "tools/list") {
		t.Errorf("unknown-tool error does not point to the served set: %q", response.Error.Message)
	}
}

// The face stamps its own label into the tool call even if another component
// supplied a policy built with a different label.
func TestToolsCall_UsesServingFaceLabel(t *testing.T) {
	var gotOrigin tools.Origin
	family := fakeFamily{name: "palace_memory", run: func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
		gotOrigin = tools.OriginFromContext(ctx)
		return tools.TextResult("ok"), nil
	}}
	otherFace := seam.FaceConfig{Enabled: true, Label: "other-face", Families: []string{family.name}}
	s := New(Options{
		// The server presents one label while the policy was built with another.
		Label:              "this-face",
		Registry:           faceRegistry(family),
		Policy:             NewPolicy(otherFace, otherFace.Families),
		ReadPermissionTier: fullPermissionTierReader(),
		Families:           otherFace.Families,
	})
	result := callResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":{"action":"query"}}}`))
	if result.IsError {
		t.Fatal("a mounted tool was refused")
	}
	if gotOrigin.Kind != seam.FaceOriginKind || gotOrigin.ID != "this-face" {
		t.Fatalf("tool origin = %+v, want the serving face identity", gotOrigin)
	}
}

// TestToolsCall_NoPolicyDeniesEverything: an unconfigured face refuses, and says
// so. Nil Policy is not "no gate".
func TestToolsCall_NoPolicyDeniesEverything(t *testing.T) {
	s := New(Options{Label: "unconfigured", Registry: faceRegistry(notifyFamily),
		ReadPermissionTier: fullPermissionTierReader()})
	result := callResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"hi"}}}`))
	if !result.IsError {
		t.Fatal("a face with no policy configured must refuse every call")
	}
}
