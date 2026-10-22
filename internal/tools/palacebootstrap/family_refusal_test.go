package palacebootstrap

// family_refusal_test.go — what palace_bootstrap REFUSES, and what a refusal looks
// like when it arrives. W-native; no quarry provenance, and a NAMED SPLIT of
// family_test.go at the refusal boundary for CLAUDE.md's 300-line bound (that file
// stood at 337 lines). It carries family_test.go's header by reference and shares its
// helpers — recordingBootstrap, callBootstrap, refusal and decodeResult — because both
// files drive the same real Handler.
//
// family_test.go keeps what reaches the service and what comes back verbatim,
// including the absent-versus-zero limit distinction. This file keeps the refusals,
// which divide cleanly into the ones this leaf owns and the ones it must NOT own:
//
//   - THIS LEAF'S: the unknown role key inside `scope` (the one decode refusal the
//     contract names by name), a wrong action, and trailing JSON;
//   - THE SERVICE'S, arriving intact: the refusal for naming neither profile nor scope
//     — the contract's spine, stated once by the stage that would otherwise do the
//     deriving — and the refusal for a profile whose per-role routing the stored shape
//     does not carry;
//   - a NIL service, refusing with no body, because an orientation with every arm
//     empty is what a surface renders as a fresh, memoryless session;
//   - an INCOMPLETE orientation, which is a SUCCESS and is here because it is the other
//     half of that same pair: absence reported as absence rather than as an empty arm.

// THE UNKNOWN-ROLE REFUSAL IS THIS DECODE. A typo inside `scope` must be refused by
// name, not arrive as an empty scope that composes with nothing — which would then
// meet the service's "neither profile nor scope" refusal and tell the caller they
// named nothing when they named one thing wrongly.
import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnUnknownScopeRoleIsRefusedAndNeverReachesTheService(t *testing.T) {
	service := &recordingBootstrap{}
	for _, arguments := range []string{
		`{"action":"bootstrap","scope":{"personl":"prime"}}`,
		`{"action":"bootstrap","scope":{"handoff":"rpg_handoff","mailbox":"inbox"}}`,
		`{"action":"bootstrap","profile":"rpg","recall":"what happened"}`,
	} {
		_, err := callBootstrap(t, service, arguments)
		if err == nil {
			t.Errorf("%s was accepted; an unknown key must be refused rather than ignored", arguments)
			continue
		}
		if code := refusal(t, err).Code; code != seam.CodeProtocolUnqualified {
			t.Errorf("%s refused with %s, want %s", arguments, code, seam.CodeProtocolUnqualified)
		}
	}
	if len(service.in) != 0 {
		t.Fatalf("a refused request reached the service: %+v", service.in)
	}
}

// A wrong or absent action, and trailing JSON, are refused before the service is
// reached. There is one action, so `action` is the one field this leaf checks itself.
func TestWrongActionAndTrailingJSONAreRefused(t *testing.T) {
	service := &recordingBootstrap{}
	for _, arguments := range []string{
		`{"action":"orient","scope":{"handoff":"h"}}`,
		`{"scope":{"handoff":"h"}}`,
		`{"action":"bootstrap"}{"action":"bootstrap"}`,
		`not json`,
	} {
		if _, err := callBootstrap(t, service, arguments); err == nil {
			t.Errorf("%s was accepted", arguments)
		}
	}
	if len(service.in) != 0 {
		t.Fatalf("a refused request reached the service: %+v", service.in)
	}
}

// AN INCOMPLETE ORIENTATION SURVIVES AS INCOMPLETE. A named role whose database is
// absent is "information, not a request": the arm is omitted, the per-role notice
// names the cause, and complete is false. Flattening any of that into an empty arm is
// how a surface comes to render a healthy first session over a database it could not
// read.
func TestAnIncompleteOrientationKeepsItsNoticeAndOmittedArm(t *testing.T) {
	service := &recordingBootstrap{response: seam.PalaceBootstrapResponse{
		Scope:    seam.PalaceBootstrapScope{Personal: "prime", Project: "missing_db"},
		Complete: false,
		Roles: []seam.PalaceBootstrapRoleStatus{
			{Role: "personal", Database: "prime", Available: true,
				Provenance: &seam.PalaceBootstrapProvenance{Database: "prime", Digest: "3f9a1c7b", Sequence: 41}},
			{Role: "project", Database: "missing_db", Available: false,
				Notice: "role project database missing_db is not catalogued"},
		},
		Recent: []seam.PalaceBootstrapStub{{ID: 3, Subject: "a felt memory"}},
	}}
	result, err := callBootstrap(t, service,
		`{"action":"bootstrap","scope":{"personal":"prime","project":"missing_db"}}`)
	if err != nil {
		t.Fatalf("an incomplete orientation is a successful read, got %v", err)
	}
	out := decodeResult(t, result)
	if out.Bootstrap.Complete {
		t.Fatal("complete came back true for an orientation with an unreadable role")
	}
	if len(out.Bootstrap.Project) != 0 {
		t.Fatalf("the unreadable role's arm was populated: %+v", out.Bootstrap.Project)
	}
	var project seam.PalaceBootstrapRoleStatus
	for _, role := range out.Bootstrap.Roles {
		if role.Role == "project" {
			project = role
		}
	}
	if project.Available || project.Notice == "" || project.Database != "missing_db" {
		t.Fatalf("the project role status came back as %+v; absence must be reported as absence", project)
	}
	if project.Provenance != nil {
		t.Fatal("a role that was never read must carry no provenance")
	}
}

// Without an explicit identity role or six-role scope, the no-argument tool
// reports every role missing and performs no store read.
func TestNoRoutingReturnsMissingRolesWithoutCallingTheService(t *testing.T) {
	service := &recordingBootstrap{}
	result, err := callBootstrap(t, service, `{"action":"bootstrap"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(service.in) != 0 {
		t.Fatalf("no-routing request reached service %d times", len(service.in))
	}
	out := decodeResult(t, result)
	if out.Bootstrap.Complete || len(out.Bootstrap.Roles) != 6 {
		t.Fatalf("missing routing result = %+v", out.Bootstrap)
	}
	for _, role := range out.Bootstrap.Roles {
		if role.Available || role.Database != "" || role.Notice == "" {
			t.Fatalf("unconfigured role was not explicit missing: %+v", role)
		}
	}
}

// A profile whose per-role routing the stored shape does not carry refuses with the
// leaf's own cause (seam.PalaceProfileRoleRoutingUnresolved), and that cause reaches
// the caller with the service's typed code rather than being reclassified here. It is
// the open prime ruling recorded in internal/seam/palace_profiles.go, and this
// asserts the family does not paper over it.
func TestAProfileWithNoRoutingRefusesWithTheLeafsOwnCause(t *testing.T) {
	service := &recordingBootstrap{failWith: seam.TypedError{
		Code:    seam.CodeProtocolUnqualified,
		Message: "Palace bootstrap profile rpg is configured but carries no per-role database routing",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace",
			Type: seam.PalaceProfileRoleRoutingUnresolved},
	}}
	_, err := callBootstrap(t, service, `{"action":"bootstrap","profile":"rpg"}`)
	typed := refusal(t, err)
	if typed.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("refusal arrived as %s, want %s", typed.Code, seam.CodeProtocolUnqualified)
	}
	var carried seam.TypedError
	if !errors.As(typed.Cause, &carried) {
		t.Fatalf("the service's typed error did not survive as a cause: %T", typed.Cause)
	}
	if carried.UnderlyingCause.Type != seam.PalaceProfileRoleRoutingUnresolved {
		t.Fatalf("underlying cause = %q, want %q",
			carried.UnderlyingCause.Type, seam.PalaceProfileRoleRoutingUnresolved)
	}
}

// A NIL SERVICE REFUSES AND ANSWERS NOTHING. An orientation with every arm empty is
// what a surface renders as a fresh, memoryless session, and "bootstrap never
// concludes 'first session' ... from a source it failed to read."
func TestNilServiceRefusesWithNoBody(t *testing.T) {
	result, err := callBootstrap(t, nil, `{"action":"bootstrap","scope":{"handoff":"rpg_handoff"}}`)
	if code := refusal(t, err).Code; code != seam.CodeRouteUnavailable {
		t.Fatalf("refused with %s, want %s", code, seam.CodeRouteUnavailable)
	}
	if result.Content != "" {
		t.Fatalf("an unwired host returned a body: %q", result.Content)
	}
}

// The advertised definition must carry a parseable schema and a description, because
// tools_list.go DROPS a family whose InputSchema is not valid JSON — a mounted family
// nobody can see. The schema must also name the six roles, because it is what a
// calling model reads before it writes a scope.
func TestDefinitionAdvertisesAParseableSchemaNamingTheSixRoles(t *testing.T) {
	definition := Definition()
	if definition.Name != FamilyName {
		t.Fatalf("definition name = %q, want %q", definition.Name, FamilyName)
	}
	var shape map[string]any
	if err := json.Unmarshal(definition.InputSchema, &shape); err != nil {
		t.Fatalf("input schema is not valid JSON: %v", err)
	}
	if definition.Description == "" {
		t.Fatal("definition advertises no description")
	}
	for _, role := range []string{"personal", "shared", "about", "project", "sessions", "handoff"} {
		if !strings.Contains(string(definition.InputSchema), `"`+role+`"`) {
			t.Errorf("the advertised schema does not name role %q", role)
		}
	}
}
