//go:build darwin

package folderpicker

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/nativeui"
)

// Choose opens the system directory sheet owned by Gormlin's CEF window.
// Cancellation remains a distinct ordinary outcome; the returned directory is
// checked again after selection in case it changed while the sheet was open.
func Choose(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if ctx == nil {
		return "", true, errors.New("folder picker requires a context")
	}
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	if !validateInitial(initial) {
		initial = ""
	}
	path, cancelled, err := nativeui.ChooseDirectory(ctx, owner, initial)
	if ctx.Err() != nil {
		return "", true, ctx.Err()
	}
	if errors.Is(err, nativeui.ErrInvalidOwner) {
		return "", false, ErrInvalidOwner
	}
	if err != nil || cancelled {
		return "", cancelled, err
	}
	selected, err := validateSelection(path)
	return selected, false, err
}
