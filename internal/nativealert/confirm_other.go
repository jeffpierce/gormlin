//go:build !windows

package nativealert

func confirmNative(Alert) (bool, error) { return false, ErrConfirmUnsupported }
