//go:build linux || darwin

package exec

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// An agent's command is launched through the sandbox with a minimal
// environment, while the job record keeps the command as the model wrote it.
func TestPrepareWrapsAgentCommandsInTheSandbox(t *testing.T) {
	t.Setenv("GH_TOKEN", "leak")
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, DataRoot: t.TempDir(), CacheRoot: t.TempDir()}
	tool := New(Table{}, nil)
	tool.confiner = confiner
	ws := t.TempDir()
	prepared, err := tool.Prepare(workspace.Override(context.Background(), ws), Params{Command: "/bin/echo", Args: []string{"hi"}, Workdir: ws})
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Release()
	if prepared.Executable != "/bin/echo" || prepared.Spec.Executable == "/bin/echo" {
		t.Fatalf("command not wrapped: record=%q launch=%q", prepared.Executable, prepared.Spec.Executable)
	}
	if prepared.Spec.Confinement != "" {
		t.Fatalf("a wrapped launch declared token confinement %q", prepared.Spec.Confinement)
	}
	if strings.Contains(strings.Join(prepared.Spec.Env, "\n"), "GH_TOKEN") {
		t.Fatal("host token reached the sandboxed environment")
	}
}
