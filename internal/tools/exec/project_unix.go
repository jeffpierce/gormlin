//go:build !windows

package exec

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/sandbox"
)

// CheckMachineSecrets has nothing to check here: only Windows keeps machine-wide
// variables where every program reads them.
func CheckMachineSecrets() error { return nil }

func (t *Tool) projectProgram(_ context.Context, _, executable string) (sandbox.Request, error) {
	return sandbox.Request{Executable: executable}, nil
}
