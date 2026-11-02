//go:build !windows

package exec

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// confineCommand refuses a declared token confinement: here the sandbox wraps
// the executable instead, and the child is never run unconfined.
func confineCommand(_ *procspawn.Cmd, c seam.ChildConfinement) (func(), error) {
	if c != "" {
		return nil, fmt.Errorf("exec: confinement %q applies only on Windows", c)
	}
	return func() {}, nil
}
