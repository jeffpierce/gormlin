package main

// native_filepick.go -- the host side of gormlin.native.file-pick.v1
// (internal/bridge/route_native_filepick.go): opens internal/nativeui's own OS
// GUI file chooser with the Gormlin window as owner, then resolves the chosen
// path through the same seam enrollment would pin, so what Admin/Details shows
// is never a wrapper and never something the page built or edited itself.
//
// This is the "operator override" half of the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md; the "known-location
// search" half already lives in internal/providerhost/codex_locate*.go.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/nativeui"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// nativeFilePickHandler closes over sh and returns the bridge.Deps callback.
// Only the one purpose this host resolves (codex-executable) is wired to a
// resolver; an unrecognized purpose is refused before a dialog ever opens.
func nativeFilePickHandler(sh *shell.Shell) bridge.NativeFilePickHandler {
	return func(ctx context.Context, purpose string) (bridge.NativeFilePickSelection, bool, error) {
		if purpose != bridge.NativeFilePickPurposeCodexExecutable {
			return bridge.NativeFilePickSelection{}, false, &nativeui.PickError{Op: "purpose", Cause: seam.RefusalUnknownAction, Err: nativeui.ErrUnknownPurpose}
		}
		selection, err := nativeui.Choose(ctx, sh.HWND(), nativeui.Request{Purpose: nativeui.PurposeCodexExecutable})
		if err != nil || selection.Cancelled {
			return bridge.NativeFilePickSelection{}, selection.Cancelled, err
		}
		resolved, locator, ok := providerhost.ResolveCodexInstallationPath(selection.Path)
		if !ok {
			return bridge.NativeFilePickSelection{}, false, &nativeui.PickError{Op: "resolve", Cause: seam.RefusalTargetNotFound, Err: nativeui.ErrInvalidSelection}
		}
		return bridge.NativeFilePickSelection{Path: resolved, InstallationPath: locator}, false, nil
	}
}
