//go:build !windows

package mcpclient

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func hideConsole(*procspawn.Cmd) {}

// confineCommand refuses a declared token confinement: here the sandbox wraps
// the executable instead, and the server is never run unconfined.
func confineCommand(_ *procspawn.Cmd, c seam.ChildConfinement) (func(), error) {
	if c != "" {
		return nil, fmt.Errorf("confinement %q applies only on Windows", c)
	}
	return func() {}, nil
}
