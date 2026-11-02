package container

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWrapRefusesEgressTheContainerCannotEnforce(t *testing.T) {
	m := fakeManager(t, "up")
	for _, mode := range []seam.EgressMode{seam.EgressDenyPrivate, seam.EgressAllowlist} {
		_, err := m.Wrap(context.Background(), Request{Sandbox: containerSandbox(), Egress: mode, Workspace: t.TempDir(), Argv: []string{"true"}})
		if err == nil || !strings.Contains(err.Error(), "a container cannot enforce "+string(mode)) {
			t.Fatalf("%s: want refusal naming the mode, got %v", mode, err)
		}
	}
}
