//go:build !windows && !linux && !darwin

package toolface

import (
	"context"
	"errors"
	"syscall"
)

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// lookupHolders: this OS has no holder lookup.
func lookupHolders(context.Context, int) (holderResult, error) {
	return holderResult{Notes: []string{"unsupported_on_this_os"}}, nil
}
