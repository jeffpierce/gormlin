package exec

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/psec"
)

// projectSandboxKeys is the scratch key that stands for HKCU\Environment.
func projectSandboxKeys(t *testing.T) []string {
	t.Helper()
	if err := psec.Supported(); err != nil {
		t.Skip(err)
	}
	return []string{scratchEnvironmentKey(t)}
}
