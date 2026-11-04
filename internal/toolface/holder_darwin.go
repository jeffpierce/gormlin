//go:build darwin

package toolface

import (
	"context"
	"errors"
	"syscall"
)

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// lookupHolders: no holder lookup on darwin, and it does not shell out.
func lookupHolders(context.Context, int) (holderResult, error) {
	return holderResult{Notes: []string{"unsupported_on_darwin"}}, nil
}
