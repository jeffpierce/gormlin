package claudecode

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func TestSuccessfulCommandWithoutExecutableIsFailed(t *testing.T) {
	runner := &fakeExec{}
	setup := newTestSetup(t, runner, map[seam.CredentialSourceKind]string{seam.CredentialSourceKindNpmExecutable: `C:\npm\npm.cmd`}, nil)
	outcome, err := setup.Install(context.Background(), "missing-executable", nil)
	if typed := refusal(t, err); typed.Detail != DetailClaudeAbsent {
		t.Fatalf("refusal: %v", typed)
	}
	if outcome.State != StateFailed || outcome.ClaudeFound || outcome.ExitCode != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}
