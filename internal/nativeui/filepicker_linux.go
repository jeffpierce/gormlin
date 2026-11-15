//go:build linux

package nativeui

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Choose uses the desktop portal's modal chooser, owned by the CEF X11 window.
// Extensionless programs remain visible; the normal resolver qualifies the result.
func Choose(ctx context.Context, owner uintptr, request Request) (Selection, error) {
	if !request.Purpose.Valid() {
		return Selection{}, pickError("purpose", seam.RefusalUnknownAction, ErrUnknownPurpose)
	}
	if err := contextCause(ctx); err != nil {
		return Selection{}, err
	}
	initial := request.Initial
	if !validInitialDirectory(initial) {
		initial = defaultInitialDirectory(request.Purpose)
	}
	path, cancelled, err := portalPick(ctx, owner, request.Purpose.title(), initial, false)
	if err != nil {
		return Selection{}, err
	}
	if cancelled {
		return Selection{Cancelled: true}, nil
	}
	chosen, err := validateChosenForPurpose(path, request.Purpose)
	return Selection{Path: chosen}, err
}

// ChooseDirectory shares the portal request lifecycle with the executable picker.
// folderpicker rechecks that the returned directory still exists.
func ChooseDirectory(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if err := contextCause(ctx); err != nil {
		return "", true, err
	}
	if !validInitialDirectory(initial) {
		initial = ""
	}
	return portalPick(ctx, owner, "Choose a workspace folder", initial, true)
}
