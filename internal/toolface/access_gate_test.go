// W-native; no quarry provenance.
//
// Regression rows for the per-call gate and the context the face builds for it:
// the contract's refusal wording, the none-is-invisible rule, the fail-closed
// mount, the opaque operation id on the writer stamp, and the detection log for
// an access-aware family that never asks.
package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

func gateServer(access seam.PalaceFaceAccess, log *slog.Logger, families ...fakeFamily) *Server {
	return New(Options{Label: "codex-label", FaceID: "codex", Access: access, ConfigRevision: 7,
		Registry: faceRegistry(families...), Policy: NewPolicy(seam.FaceConfig{Label: "codex-label"}, faceNames(families...)),
		ReadPermissionTier: fullPermissionTierReader(), Families: faceNames(families...), Log: log})
}

func TestGate_RefusalNamesFaceDatabaseAndTheFix(t *testing.T) {
	s := gateServer(seam.PalaceFaceAccess{Databases: map[string]seam.PalaceAccessLevel{
		"gormlin_bugs": seam.PalaceAccessWrite, "secret": seam.PalaceAccessNone}}, nil)
	gate := s.newCallGate("op-1", slog.Default())

	err := gate.Authorize(context.Background(), seam.PalaceAccessRequest{
		Family: "palace_memory", Action: "save", Class: seam.PalaceAccessClassWrite, Databases: []string{"prime"}})
	want := "ERR-PALACE-ACCESS: Tool face 'codex' has read-only access to prime, so palace_memory save was refused. Change it in Admin > Integrations."
	if err == nil || err.Error() != want {
		t.Fatalf("refusal = %v, want %q", err, want)
	}
	err = gate.Authorize(context.Background(), seam.PalaceAccessRequest{
		Family: "palace_memory", Action: "get", Class: seam.PalaceAccessClassRead, Databases: []string{"secret"}})
	if err == nil || !strings.Contains(err.Error(), "has no access to secret") {
		t.Fatalf("a none database must read 'has no access to': %v", err)
	}
	// One refusing database among several refuses the whole operation.
	err = gate.Authorize(context.Background(), seam.PalaceAccessRequest{
		Family: "palace_crosslink", Action: "link", Class: seam.PalaceAccessClassWrite,
		Databases: []string{"gormlin_bugs", "prime"}})
	if err == nil || !strings.Contains(err.Error(), "read-only access to prime") {
		t.Fatalf("a two-database write must be refused on the read-only end: %v", err)
	}
	if err := gate.Authorize(context.Background(), seam.PalaceAccessRequest{
		Family: "palace_memory", Action: "save", Class: seam.PalaceAccessClassWrite, Databases: []string{"gormlin_bugs"}}); err != nil {
		t.Fatalf("a write to a write database was refused: %v", err)
	}
	// A write that names nothing, and a class that is neither, fail closed.
	for _, req := range []seam.PalaceAccessRequest{
		{Family: "palace_memory", Action: "save", Class: seam.PalaceAccessClassWrite},
		{Family: "palace_memory", Action: "get", Class: "sideways", Databases: []string{"gormlin_bugs"}},
	} {
		if err := gate.Authorize(context.Background(), req); err == nil {
			t.Errorf("request %+v was allowed; it must fail closed", req)
		}
	}
	if gate.Visible("secret") || !gate.Visible("prime") || !gate.Visible("gormlin_bugs") {
		t.Errorf("visibility: a none database must be invisible and every other visible")
	}
	if gate.Decisions() != 6 {
		t.Errorf("gate counted %d decisions, want 6", gate.Decisions())
	}
}

// capturingFamily records what the face put on the context for one call.
type capture struct {
	stamp   seam.WriterStamp
	stamped bool
	gate    seam.PalaceGate
	callID  string
}

func capturingFamily(name string, got *capture, asks bool) fakeFamily {
	return fakeFamily{name: name, run: func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		got.stamp, got.stamped = seam.WriterFrom(ctx)
		got.gate, got.callID = seam.PalaceGateFrom(ctx), call.ID
		if asks {
			if err := seam.AuthorizePalace(ctx, seam.PalaceAccessRequest{Family: name, Action: "query",
				Class: seam.PalaceAccessClassRead, Databases: []string{"prime"}}); err != nil {
				return tools.ToolResult{}, err
			}
		}
		return tools.TextResult("ok"), nil
	}}
}

func TestToolsCall_PutsGateAndFaceStampOnTheContext(t *testing.T) {
	var got capture
	s := gateServer(seam.PalaceFaceAccess{}, nil, capturingFamily(palacememory.FamilyName, &got, true))
	call := func() string {
		resp := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":{"action":"query"}}}`)
		if result := callResult(t, resp); result.IsError {
			t.Fatalf("call failed: %+v", result)
		}
		return got.callID
	}
	first := call()
	if got.gate == nil || !got.stamped {
		t.Fatalf("the face must put a gate and a stamp on every call: gate=%v stamped=%v", got.gate, got.stamped)
	}
	want := seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: "face:codex", OperationID: first}
	if got.stamp != want {
		t.Fatalf("stamp = %+v, want %+v (Model and Route stay empty)", got.stamp, want)
	}
	if len(first) != 32 || strings.HasPrefix(first, "toolface-") {
		t.Errorf("operation id %q must be an opaque id, not the restart-at-1 sequence", first)
	}
	if second := call(); second == first {
		t.Errorf("two calls shared operation id %q", first)
	}
}

func TestToolsCall_AccessAwareFamilyThatNeverAsksIsLoggedAsAnError(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var got capture
	s := gateServer(seam.PalaceFaceAccess{}, log, capturingFamily(palacememory.FamilyName, &got, false))
	handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":{"action":"save"}}}`)
	out := buf.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "without asking the face gate") ||
		!strings.Contains(out, "family=palace_memory") || !strings.Contains(out, "action=save") {
		t.Fatalf("a family that finished without asking must log an ERROR naming family and action:\n%s", out)
	}

	// A family that asks leaves no such record.
	buf.Reset()
	s = gateServer(seam.PalaceFaceAccess{}, log, capturingFamily(palacememory.FamilyName, &got, true))
	handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":{"action":"query"}}}`)
	if strings.Contains(buf.String(), "without asking") {
		t.Fatalf("a family that asked was reported as a gap:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "decision=allowed") || !strings.Contains(buf.String(), "database=prime") {
		t.Errorf("the gate decision left no receipt line:\n%s", buf.String())
	}
}

func TestMountFamilies_RefusesAFamilyNotDeclaredAccessAware(t *testing.T) {
	familyMounters["palace_undeclared"] = func(*tools.Registry, FamilyDeps) bool { return true }
	defer delete(familyMounters, "palace_undeclared")

	_, mounted, unavailable := MountFamilies([]string{"palace_undeclared"}, FamilyDeps{})
	if len(mounted) != 0 || len(unavailable) != 1 || !strings.Contains(unavailable[0], "palace_undeclared") ||
		!strings.Contains(unavailable[0], "not declared access-aware") {
		t.Fatalf("mounted=%v unavailable=%v: an undeclared family must be refused with a named cause", mounted, unavailable)
	}
	if got := len(AccessAwareFamilies()); got != 11 {
		t.Errorf("the access-aware set has %d families, want the 11 Palace families", got)
	}
	var names []string
	for name := range familyMounters {
		if name != "palace_undeclared" && !IsAccessAware(name) {
			names = append(names, name)
		}
	}
	if len(names) != 0 {
		t.Errorf("mountable families missing from the access-aware declaration: %v", names)
	}
}

func TestGateRefusalReachesTheCallerAsAToolError(t *testing.T) {
	var got capture
	s := gateServer(seam.PalaceFaceAccess{Databases: map[string]seam.PalaceAccessLevel{"prime": seam.PalaceAccessNone}},
		nil, capturingFamily(palacememory.FamilyName, &got, true))
	resp := handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":{"action":"query"}}}`)
	result := callResult(t, resp)
	if !result.IsError || len(result.Content) == 0 || result.Content[0].Text == nil ||
		!strings.Contains(*result.Content[0].Text, seam.CodePalaceAccess) {
		raw, _ := json.Marshal(result)
		t.Fatalf("the refusal must come back as a tool error carrying %s: %s", seam.CodePalaceAccess, raw)
	}
}
