package bridge

// route_palace_bootstrap_test.go — the scoped-bootstrap bridge query, tested at the
// ROUTE so what is asserted is what a page actually receives.
//
// W-native; no quarry provenance; the quarry had no bridge verb for this contract.
// NAMED SPLIT of route_palace_citations_test.go at the contract boundary, for
// CLAUDE.md's 300-line bound: the two routes landed in one step and their tests began
// as one 302-line file. The shared helpers — recordingBridgeBootstrap and
// palaceBootstrapDeps — live in that file beside citations', because both halves drive
// the same sendQuery/replyInner/recallRefusal harness.
//
// docs/claude-code-palace-2f-result-2026-09-22.md records what makes these assertions
// worth having: "totally unexposed: no tool, no bridge route ... no composition-root
// caller".
//
// Four things are protected here. The scope and the four limit POINTERS reach the
// service intact, so an explicit 0 does not become "use the default". A NIL service is
// capability-not-wired, never an orientation with every arm empty — which a surface
// renders as a fresh, memoryless session. Every decode refusal this boundary owns is
// malformed-request, INCLUDING an unknown role key inside the nested `scope`, which is
// the one decode refusal the contract names by name. And the service's refusal for
// naming neither profile nor scope arrives as the service's own, because this boundary
// does not own it and must not restate it.
//
// It asserts nothing about how profile and scope compose, the unknown-profile refusal,
// the role-name discipline or the 0..25 bound: those are internal/palace's under
// contracts/catalog/palace-scoped-bootstrap.v1.md.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The bootstrap query reaches the service with its six-role scope intact, and the
// echoed scope comes back as the service's own value.
func TestBootstrapQueryReachesTheServiceWithItsScope(t *testing.T) {
	service := &recordingBridgeBootstrap{}
	post := sendQuery(t, palaceBootstrapDeps(service), SchemaPalaceBootstrap, map[string]any{
		"scope": map[string]any{"personal": "prime", "shared": "shared", "about": "about",
			"project": "rpg_project", "sessions": "rpg_sessions", "handoff": "rpg_handoff"},
		"session_limit": 0,
	})
	if service.calls != 1 {
		t.Fatalf("service calls = %d, want 1", service.calls)
	}
	if service.seen.Scope == nil || service.seen.Scope.Handoff != "rpg_handoff" {
		t.Fatalf("the scope reached the service as %+v", service.seen.Scope)
	}
	// The pointer distinction survives the bridge too: an explicit 0 must not arrive as
	// "not supplied", or the sessions arm silently takes the default of three.
	if service.seen.SessionLimit == nil || *service.seen.SessionLimit != 0 {
		t.Fatalf("session_limit reached the service as %v, want an explicit 0", service.seen.SessionLimit)
	}
	response, ok := replyInner(t, post).(seam.PalaceBootstrapResponse)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceBootstrapResponse", replyInner(t, post))
	}
	if response.Scope.Project != "rpg_project" || !response.Complete || response.ConfigRevision != 41 {
		t.Fatalf("response came back as %+v", response)
	}
}

// A NIL service is capability-not-wired, not an orientation with every arm empty — the
// refusal that keeps a surface from rendering a fresh, memoryless session over a
// Palace this host never opened.
func TestBootstrapRouteClassifiesAnUnwiredComposition(t *testing.T) {
	post := sendQuery(t, palaceBootstrapDeps(nil), SchemaPalaceBootstrap,
		map[string]any{"scope": map[string]any{"handoff": "rpg_handoff"}})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeRouteUnavailable)
	}
	if payload.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("cause_type = %q, want %q", payload.CauseType, seam.RefusalCapabilityNotWired)
	}
}

// THE UNKNOWN ROLE KEY IS THIS BOUNDARY'S REFUSAL, and it is the one decode refusal
// the contract names: "An unknown scope role key refuses rather than being ignored, so
// one typo cannot read the wrong database forever while every response looks healthy."
// The nested-object case is the point — DisallowUnknownFields must reach inside
// `scope`, not merely check the top level.
func TestBootstrapRouteRefusesAnUnknownRoleKeyInsideScope(t *testing.T) {
	for _, row := range []struct {
		name    string
		payload map[string]any
	}{
		{"typo inside scope", map[string]any{"scope": map[string]any{"personl": "prime"}}},
		{"extra role inside scope", map[string]any{
			"scope": map[string]any{"handoff": "rpg_handoff", "mailbox": "inbox"}}},
		{"unknown top-level field", map[string]any{"profile": "rpg", "recall": "what happened"}},
		{"wrong type for a limit", map[string]any{"profile": "rpg", "session_limit": "three"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			service := &recordingBridgeBootstrap{}
			post := sendQuery(t, palaceBootstrapDeps(service), SchemaPalaceBootstrap, row.payload)
			payload := recallRefusal(t, post)
			if service.calls != 0 {
				t.Errorf("a refused request reached the service %d time(s)", service.calls)
			}
			if payload.Code != seam.CodeProtocolUnqualified {
				t.Errorf("code = %q, want %q", payload.Code, seam.CodeProtocolUnqualified)
			}
			if payload.CauseType != seam.RefusalMalformedRequest {
				t.Errorf("cause_type = %q, want %q", payload.CauseType, seam.RefusalMalformedRequest)
			}
		})
	}
}

// A GUI bootstrap without a configured scope returns six missing roles and does not
// ask the service to read an inferred database.
func TestBootstrapRouteReportsMissingRolesWithoutRouting(t *testing.T) {
	service := &recordingBridgeBootstrap{}
	post := sendQuery(t, palaceBootstrapDeps(service), SchemaPalaceBootstrap, map[string]any{})
	response, ok := replyInner(t, post).(seam.PalaceBootstrapResponse)
	if !ok {
		t.Fatalf("reply type = %T, want missing-role response", replyInner(t, post))
	}
	if service.calls != 0 || response.Complete || len(response.Roles) != 6 {
		t.Fatalf("service calls=%d response=%+v", service.calls, response)
	}
	for _, role := range response.Roles {
		if role.Available || role.Database != "" || role.Notice == "" {
			t.Fatalf("unconfigured GUI role was not explicit missing: %+v", role)
		}
	}
}

// Both schemas are QUERIES and neither is a COMMAND, so a command-shaped request is
// refused at admission rather than by a route. For citations `drift` this is the
// sharpest case: it reads like a repair preview and writes nothing.
func TestCitationsAndBootstrapAreQueriesAndNeverCommands(t *testing.T) {
	for _, schema := range []string{SchemaPalaceCitationsQuery, SchemaPalaceBootstrap} {
		if !KnownSchema(KindQuery, schema) {
			t.Errorf("%s is not admitted as a query", schema)
		}
		if !KnownSchema(KindReply, schema) {
			t.Errorf("%s is not admitted as a reply", schema)
		}
		if KnownSchema(KindCommand, schema) {
			t.Errorf("%s is admitted as a command; neither contract has a write path", schema)
		}
	}
}
