package palacebootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"reflect"
	"testing"
)

// accGate records every request and answers with err.
type accGate struct {
	got []seam.PalaceAccessRequest
	err error
}

func (g *accGate) Authorize(_ context.Context, r seam.PalaceAccessRequest) error {
	g.got = append(g.got, r)
	return g.err
}
func (g *accGate) Visible(string) bool { return true }

// accService resolves a fixed routing and records the request it is asked to
// execute. A bare Bootstrap call after a refusal would show up in ran.
type accService struct {
	seam.PalaceBootstrapService
	ran      []seam.PalaceBootstrapRequest
	resolved seam.PalaceBootstrapScope
}

func (s *accService) ResolveBootstrapScope(context.Context, seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error) {
	return s.resolved, nil
}
func (s *accService) Bootstrap(_ context.Context, r seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	s.ran = append(s.ran, r)
	return seam.PalaceBootstrapResponse{}, nil
}

func routing() seam.PalaceBootstrapScope {
	return seam.PalaceBootstrapScope{Personal: "prime", Shared: "jeff", About: "jeff", Project: "gormlin", Sessions: "prime_sessions", Handoff: "prime_handoff"}
}

func TestBootstrapAuthorizesAllResolvedRolesBeforeAnythingIsRead(t *testing.T) {
	service := &accService{resolved: routing()}
	gate := &accGate{err: errors.New("ERR-PALACE-ACCESS: refused")}
	ctx := seam.WithPalaceGate(context.Background(), gate)
	_, err := Handler(service)(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap","profile":"codex"}`)})
	if err != gate.err {
		t.Fatalf("refusal was not returned unchanged: %v", err)
	}
	want := seam.PalaceAccessRequest{Family: FamilyName, Action: "bootstrap", Class: seam.PalaceAccessClassRead,
		Databases: []string{"prime", "jeff", "gormlin", "prime_sessions", "prime_handoff"}}
	if len(gate.got) != 1 || !reflect.DeepEqual(gate.got[0], want) {
		t.Fatalf("gate saw %#v, want %#v", gate.got, want)
	}
	if len(service.ran) != 0 {
		t.Fatalf("Bootstrap ran after a refusal: %#v", service.ran)
	}
}

func TestAllowedBootstrapRunsTheAuthorizedRoutingExactly(t *testing.T) {
	service := &accService{resolved: routing()}
	ctx := seam.WithPalaceGate(context.Background(), &accGate{})
	if _, err := Handler(service)(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap","profile":"codex"}`)}); err != nil {
		t.Fatal(err)
	}
	if len(service.ran) != 1 || service.ran[0].Scope == nil || *service.ran[0].Scope != routing() || service.ran[0].Profile != "codex" {
		t.Fatalf("executed request is not the authorized routing: %#v", service.ran)
	}
}

func TestInAppBootstrapIsUnchangedWithoutAGate(t *testing.T) {
	service := &accService{}
	if _, err := Handler(service)(context.Background(), tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap","profile":"codex"}`)}); err != nil {
		t.Fatal(err)
	}
	if len(service.ran) != 1 || service.ran[0].Scope != nil {
		t.Fatalf("in-app request was rewritten: %#v", service.ran)
	}
}
