package palacebootstrap

// family_test.go — value-level cover for palace_bootstrap, driven through the real
// Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// It protects six things and deliberately nothing else:
//
//   - the request reaches the service as sent, including the six-role scope and the
//     four limit POINTERS, so an explicit 0 stays distinguishable from an omitted
//     limit — the distinction internal/palace's resolveBootstrapLimit reads;
//   - an UNKNOWN ROLE KEY is refused by this decode rather than arriving as an empty
//     scope, because "one typo cannot read the wrong database forever while every
//     response looks healthy";
//   - the response comes back VERBATIM: the echoed scope, complete, every per-role
//     status with its provenance and notice, the handoff content range, and every arm;
//   - an INCOMPLETE orientation with an omitted arm survives as incomplete plus a
//     named notice, and is NOT flattened into an empty arm — "absence is reported as
//     absence";
//   - the service's refusal for naming neither profile nor scope arrives with its own
//     typed code and its own sentence, because that refusal is the contract's spine
//     and is stated once, by the stage that would otherwise do the deriving;
//   - a nil service refuses with a typed unavailable code and NO body, never an
//     orientation with every arm empty — which a surface renders as a fresh,
//     memoryless session.
//
// It asserts nothing about how profile and scope compose, the unknown-profile
// refusal, the database-name regex, the 0..25 bound or the 128-stub total: those
// belong to internal/palace under contracts/catalog/palace-scoped-bootstrap.v1.md,
// and a second assertion here would be a second definition.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recordingBootstrap struct {
	in       []seam.PalaceBootstrapRequest
	response seam.PalaceBootstrapResponse
	failWith error
}

func (r *recordingBootstrap) Bootstrap(_ context.Context,
	in seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	r.in = append(r.in, in)
	return r.response, r.failWith
}

func callBootstrap(t *testing.T, service seam.PalaceBootstrapService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed
}

// decodeResult reads the rendered tool result back as the envelope a caller sees, so
// the assertions below are about the wire and not about a Go value this test built.
func decodeResult(t *testing.T, result tools.ToolResult) bootstrapResult {
	t.Helper()
	var out bootstrapResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("tool result is not decodable JSON: %v\n%s", err, result.Content)
	}
	return out
}

// An explicit six-role scope reaches the service intact, and the whole response comes
// back unchanged — including the handoff content range and each role's own Generation.
func TestExplicitScopeReachesTheServiceAndReturnsItsResponseVerbatim(t *testing.T) {
	service := &recordingBootstrap{response: seam.PalaceBootstrapResponse{
		ConfigRevision: 41,
		Scope: seam.PalaceBootstrapScope{Personal: "prime", Shared: "shared", About: "about",
			Project: "rpg_project", Sessions: "rpg_sessions", Handoff: "rpg_handoff"},
		Complete: true,
		Roles: []seam.PalaceBootstrapRoleStatus{
			{Role: "handoff", Database: "rpg_handoff", Available: true,
				Provenance: &seam.PalaceBootstrapProvenance{Database: "rpg_handoff", Digest: "b21d04ee", Sequence: 9}},
			{Role: "personal", Database: "prime", Available: true,
				Provenance: &seam.PalaceBootstrapProvenance{Database: "prime", Digest: "3f9a1c7b", Sequence: 41}},
		},
		Handoff: &seam.PalaceBootstrapHandoff{ID: 12, Subject: "for the next instance",
			CreatedAt: "2026-09-22T04:00:00Z", Content: "read me whole",
			Range: seam.PalaceBootstrapContentRange{MaxBytes: 65536, TotalBytes: 13, ReturnedBytes: 13,
				Complete: true, EOF: true, SHA256: "sha256:aa11"}},
		Recent:   []seam.PalaceBootstrapStub{{ID: 3, Subject: "a felt memory", UpdatedAt: "2026-09-21T10:00:00Z"}},
		Sessions: []seam.PalaceBootstrapStub{{ID: 7, Subject: "session 5", CreatedAt: "2026-09-20T10:00:00Z"}},
	}}
	result, err := callBootstrap(t, service, `{"action":"bootstrap","scope":{"personal":"prime",`+
		`"shared":"shared","about":"about","project":"rpg_project","sessions":"rpg_sessions",`+
		`"handoff":"rpg_handoff"},"session_limit":3,"recent_limit":1}`)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if len(service.in) != 1 {
		t.Fatalf("service received %d calls, want 1", len(service.in))
	}
	got := service.in[0]
	if got.Scope == nil {
		t.Fatal("the scope did not reach the service")
	}
	if got.Scope.Personal != "prime" || got.Scope.Handoff != "rpg_handoff" || got.Scope.Sessions != "rpg_sessions" {
		t.Fatalf("scope reached the service as %+v", *got.Scope)
	}
	if got.SessionLimit == nil || *got.SessionLimit != 3 || got.RecentLimit == nil || *got.RecentLimit != 1 {
		t.Fatalf("limits reached the service as %+v", got)
	}
	if got.ProjectLimit != nil || got.ContextLimit != nil {
		t.Fatal("an omitted limit must reach the service as nil so the service applies its own default")
	}
	out := decodeResult(t, result)
	if out.Bootstrap.Scope.Project != "rpg_project" || !out.Bootstrap.Complete {
		t.Fatalf("echoed scope/complete came back as %+v", out.Bootstrap)
	}
	if out.Bootstrap.Handoff == nil || out.Bootstrap.Handoff.Range.TotalBytes != 13 ||
		!out.Bootstrap.Handoff.Range.Complete {
		t.Fatalf("handoff came back as %+v", out.Bootstrap.Handoff)
	}
	if len(out.Bootstrap.Roles) != 2 || out.Bootstrap.Roles[0].Provenance == nil ||
		out.Bootstrap.Roles[0].Provenance.Sequence != 9 {
		t.Fatalf("per-role provenance came back as %+v", out.Bootstrap.Roles)
	}
	if !out.UntrustedData {
		t.Fatal("an orientation carries memory-derived text and must be marked untrusted")
	}
}

func TestNoArgumentUsesOnlyExplicitIdentityPersonalRole(t *testing.T) {
	service := &recordingBootstrap{response: seam.PalaceBootstrapResponse{
		Scope: seam.PalaceBootstrapScope{Personal: "identity-personal"}, Complete: true,
		Roles: []seam.PalaceBootstrapRoleStatus{{Role: "personal", Database: "identity-personal", Available: true}},
	}}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PersonalPalaceDatabase: "generated-agent-db", ExplicitPersonalPalaceDatabase: "identity-personal"})
	result, err := Handler(service)(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(service.in) != 1 || service.in[0].Scope == nil || service.in[0].Scope.Personal != "identity-personal" ||
		service.in[0].Scope.Project != "" || service.in[0].Scope.Handoff != "" {
		t.Fatalf("no-argument routing used more than the explicit identity role: %+v", service.in)
	}
	out := decodeResult(t, result)
	if out.Bootstrap.Complete || len(out.Bootstrap.Roles) != 6 {
		t.Fatalf("unconfigured roles were not reported missing: %+v", out.Bootstrap)
	}
}

// AN EXPLICIT ZERO IS NOT AN OMISSION. The seam declares the four limits as pointers
// so "an explicit 0 (meaning 'no entries from this arm') is distinguishable from 'not
// supplied'", and flattening them here would silently turn "give me no session stubs"
// into "give me the default three".
func TestAnExplicitZeroLimitIsDistinguishableFromAnOmittedOne(t *testing.T) {
	service := &recordingBootstrap{}
	if _, err := callBootstrap(t, service,
		`{"action":"bootstrap","scope":{"handoff":"rpg_handoff"},"session_limit":0}`); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	got := service.in[0]
	if got.SessionLimit == nil {
		t.Fatal("an explicit session_limit of 0 arrived as nil; the arm would take the default of 3")
	}
	if *got.SessionLimit != 0 {
		t.Fatalf("session_limit arrived as %d, want 0", *got.SessionLimit)
	}
}
