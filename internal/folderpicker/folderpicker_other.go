//go:build !windows && !darwin && !linux

package folderpicker

import "context"

// Choose is deliberately explicit on platforms without the Win32 picker.
// The caller can keep onboarding usable by treating ErrUnavailable as a
// capability result instead of silently falling back to a fake path.
func Choose(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	return "", false, ErrUnavailable
}
