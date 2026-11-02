package exec

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// A non-default egress mode on a host-sandboxed agent is refused with the
// cause, for foreground and background alike (both go through Prepare); the
// default mode still prepares.
func TestPrepareRefusesEgressTheOSSandboxCannotEnforce(t *testing.T) {
	ws := t.TempDir()
	for mode, wantErr := range map[seam.EgressMode]bool{seam.EgressDenyPrivate: true, seam.EgressAllowlist: true, seam.EgressDefault: false, "": false} {
		tool := New(Table{}, nil).WithContainerMode(&ContainerMode{
			Select: func(context.Context, string) (seam.AgentSandbox, seam.EgressMode) {
				return seam.AgentSandbox{Agent: "a", Mode: seam.SandboxOS}, mode
			},
		})
		_, err := tool.Prepare(workspace.Override(context.Background(), ws), Params{Command: "echo", Args: []string{"hi"}, Workdir: ws})
		if wantErr {
			if err == nil || !strings.Contains(err.Error(), "cannot enforce") || !strings.Contains(err.Error(), string(mode)) {
				t.Fatalf("mode %q: want typed refusal, got %v", mode, err)
			}
		} else if err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
	}
}
