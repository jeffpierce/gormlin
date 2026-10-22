//go:build !darwin || !cgo

package capture

import "context"

func CaptureWithDispatcher(ctx context.Context, target uintptr, ownerPID uint32, _ MainDispatch) (Result, error) {
	return Capture(ctx, target, ownerPID)
}
