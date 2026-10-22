package bridge

// The consent gate of contracts/catalog/claude-code-setup.v1.md, checked at the
// boundary it has to hold at. Installing software on someone's machine is the one
// command in this product that runs a package manager, so "the page showed the user
// exactly this line" is a REQUEST FIELD the host verifies, not a UI convention we
// trust. These checks pin that a request with no consent and a request with the
// wrong consent both refuse with their own closed cause and never reach the host
// handler at all.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/claudecode"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func claudeCodeDeps(install ClaudeCodeInstallHandler) Deps {
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:    NewLanes(DefaultLaneConfig(), nil),

		ClaudeCodeInstall: install,
	}
}

func claudeCodeSignInDeps(handler ClaudeCodeSignInHandler) Deps {
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:    NewLanes(DefaultLaneConfig(), nil), ClaudeCodeSignIn: handler,
	}
}

// sendClaudeCodeInstall drives one real page message through the registered channel
// callback and returns the single posted message, whether it is the refusal reply or
// the first progress event.
func sendClaudeCodeInstall(t *testing.T, deps Deps, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": SchemaClaudeCodeInstall,
		"correlation_id": "corr-install",
		"payload":        payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindCommand), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no message posted for the Claude Code install command")
	return postedMessage{}
}

func sendClaudeCodeSignIn(t *testing.T, deps Deps, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": SchemaClaudeCodeSignIn,
		"correlation_id": "corr-signin",
		"payload":        payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindCommand), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no message posted for the Claude Code sign-in command")
	return postedMessage{}
}

func installRefusalCause(t *testing.T, posted postedMessage) (seam.Code, seam.RefusalCause) {
	t.Helper()
	payload, ok := posted.payload.(errorPayload)
	if !ok {
		t.Fatalf("posted payload %T is not a bridge error reply; the command was admitted", posted.payload)
	}
	return payload.Payload.Code, payload.Payload.CauseType
}

func TestClaudeCodeInstallRefusesWithoutTheExactConsentedCommandLine(t *testing.T) {
	calls := 0
	handler := func(context.Context, string, func(string)) (ClaudeCodeInstallOutcome, error) {
		calls++
		return ClaudeCodeInstallOutcome{}, nil
	}
	for _, probe := range []struct {
		name    string
		payload map[string]any
		want    seam.RefusalCause
	}{
		{"no consent field at all", map[string]any{"command_id": "cmd-1"}, seam.RefusalMissingCoordinates},
		{"empty consent", map[string]any{"command_id": "cmd-1", "consented_command_line": ""}, seam.RefusalMissingCoordinates},
		{"a different command line", map[string]any{"command_id": "cmd-1", "consented_command_line": "npm install -g something-else"}, seam.RefusalPolicyHold},
		{"the package with an extra flag", map[string]any{"command_id": "cmd-1", "consented_command_line": claudecode.InstallCommandLine + " --force"}, seam.RefusalPolicyHold},
		{"no command_id", map[string]any{"consented_command_line": claudecode.InstallCommandLine}, seam.RefusalMissingCoordinates},
		{"an unknown field", map[string]any{"command_id": "cmd-1", "consented_command_line": claudecode.InstallCommandLine, "package": "other"}, seam.RefusalMalformedRequest},
	} {
		t.Run(probe.name, func(t *testing.T) {
			code, cause := installRefusalCause(t, sendClaudeCodeInstall(t, claudeCodeDeps(handler), probe.payload))
			if cause != probe.want {
				t.Errorf("cause_type = %q, want %q (code %s)", cause, probe.want, code)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("host install handler ran %d times; every one of these requests must be refused before it", calls)
	}
}

// An unwired host is capability-not-wired, never a reported install: a page must not
// be able to read "done" out of a composition that cannot install anything.
func TestClaudeCodeInstallRefusesAnUnwiredHost(t *testing.T) {
	posted := sendClaudeCodeInstall(t, claudeCodeDeps(nil), map[string]any{
		"command_id": "cmd-1", "consented_command_line": claudecode.InstallCommandLine})
	code, cause := installRefusalCause(t, posted)
	if code != seam.CodeRouteUnavailable || cause != seam.RefusalCapabilityNotWired {
		t.Errorf("unwired refusal = %s/%s, want %s/%s", code, cause, seam.CodeRouteUnavailable, seam.RefusalCapabilityNotWired)
	}
}

// Install and direct sign-in are commands. The allowlist enforces their message
// kinds before any route sees the envelope.
func TestClaudeCodeSchemasAreRegisteredForTheirOwnKindsOnly(t *testing.T) {
	if !KnownSchema(KindCommand, SchemaClaudeCodeInstall) || !KnownSchema(KindReply, SchemaClaudeCodeInstall) ||
		!KnownSchema(KindEvent, SchemaClaudeCodeInstall) {
		t.Error("the install needs command, reply and event registrations: it streams its state row")
	}
	if KnownSchema(KindQuery, SchemaClaudeCodeInstall) {
		t.Error("the install is registered for the query kind; installing is never a read")
	}
	if KnownSchema(KindQuery, SchemaClaudeCodeSignIn) || !KnownSchema(KindCommand, SchemaClaudeCodeSignIn) ||
		!KnownSchema(KindReply, SchemaClaudeCodeSignIn) {
		t.Error("the direct sign-in action needs command and reply registrations only")
	}
	if KnownSchema(KindEvent, SchemaClaudeCodeSignIn) {
		t.Error("the sign-in is registered for the event kind; its launch returns once and streams nothing")
	}
}

func TestClaudeCodeSignInDirectCommandNeedsOnlyIdentity(t *testing.T) {
	var decoded claudeCodeSignInCommand
	if !decodeDiscovery([]byte(`{"command_id":"cmd-1"}`), &decoded) || decoded.CommandID != "cmd-1" {
		t.Fatalf("direct sign-in body failed strict decode: %+v", decoded)
	}
	var launchedPath string
	var launchedArgs []string
	setup := claudecode.New(nil, "principal-1", slog.New(slog.NewTextHandler(io.Discard, nil)),
		claudecode.WithLocator(func(seam.CredentialSourceKind) (string, bool) {
			return "/Applications/Claude Code/claude", true
		}),
		claudecode.WithLauncher(func(_ context.Context, executable string, args []string) error {
			launchedPath = executable
			launchedArgs = append([]string(nil), args...)
			return nil
		}),
	)
	handler := func(ctx context.Context, commandID string) (ClaudeCodeSignInPlan, error) {
		if commandID != "cmd-1" {
			t.Fatalf("command_id = %q, want cmd-1", commandID)
		}
		outcome, err := setup.SignIn(ctx, commandID)
		return ClaudeCodeSignInPlan{CommandLine: outcome.Plan.CommandLine,
			ResolvedFrom: outcome.Plan.ResolvedFrom, ClaudePath: outcome.Plan.ClaudePath}, err
	}
	posted := sendClaudeCodeSignIn(t, claudeCodeSignInDeps(handler), map[string]any{"command_id": "cmd-1"})
	wrapped, ok := posted.payload.(outboundPayload)
	if !ok {
		t.Fatalf("reply = %#v, want correlated bridge payload", posted.payload)
	}
	reply, ok := wrapped.Inner.(ClaudeCodeSignInReply)
	if !ok || reply.State != "launched" || reply.CommandID != "cmd-1" {
		t.Fatalf("reply = %#v, want launched for cmd-1", posted.payload)
	}
	if launchedPath != "/Applications/Claude Code/claude" || len(launchedArgs) != 0 {
		t.Fatalf("production setup launch = %q %v, want exact resolved path and no guessed args", launchedPath, launchedArgs)
	}
}

func TestClaudeCodeSignInRejectsMissingIdentityAndUnknownFields(t *testing.T) {
	calls := 0
	handler := func(context.Context, string) (ClaudeCodeSignInPlan, error) {
		calls++
		return ClaudeCodeSignInPlan{}, nil
	}
	for _, payload := range []map[string]any{
		{"consented_command_line": "ignored"},
		{"command_id": "cmd-1", "consented_command_line": "ignored"},
		{"command_id": "cmd-1", "other": true},
	} {
		posted := sendClaudeCodeSignIn(t, claudeCodeSignInDeps(handler), payload)
		if _, ok := posted.payload.(errorPayload); !ok {
			t.Fatalf("payload %v posted %#v, want a refusal", payload, posted.payload)
		}
	}
	if calls != 0 {
		t.Fatalf("handler calls = %d, want zero for invalid command bodies", calls)
	}
}
