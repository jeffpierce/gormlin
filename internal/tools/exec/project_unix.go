//go:build !windows

package exec

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/sandbox"
)

func checkMachineSecrets() error { return nil }

func (t *Tool) projectProgram(_ context.Context, _, executable string) (sandbox.Request, error) {
	return sandbox.Request{Executable: executable}, nil
}
