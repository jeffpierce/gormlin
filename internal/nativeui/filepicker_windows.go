//go:build windows

package nativeui

// The Win32 common file dialog (IFileOpenDialog) opening. The dialog runs on a
// locked apartment-threaded OS thread and stays owned by the Gormlin window that
// asked for it, so it is modal to the product rather than a free-floating window.
// Context cancellation closes that owned modal window; nothing else about the
// machine is touched.

import (
	"context"
	"runtime"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

const (
	fosNoChangedir     = 0x00000008
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800
	fosFileMustExist   = 0x00001000
	sigdnFilePath      = 0x80058000
	hresultCancelled   = 0x800704C7
)

// Choose opens the dialog and returns only the absolute path the operator chose.
// A cancel is an ordinary Selection, not an error.
func Choose(ctx context.Context, owner uintptr, request Request) (Selection, error) {
	if !request.Purpose.Valid() {
		return Selection{}, pickError("purpose", seam.RefusalUnknownAction, ErrUnknownPurpose)
	}
	if err := contextCause(ctx); err != nil {
		return Selection{}, err
	}
	if !validOwner(owner) {
		return Selection{}, pickError("owner", seam.RefusalDependencyUnavailable, ErrInvalidOwner)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		return Selection{}, pickError("initialize", seam.RefusalDependencyUnavailable, err)
	}
	defer windows.CoUninitialize()
	return show(ctx, owner, request)
}

// show configures and runs one dialog. Every HRESULT failure becomes a classified
// refusal; no raw platform text reaches a surface.
func show(ctx context.Context, owner uintptr, request Request) (Selection, error) { //nolint:gocyclo // one linear dialog life
	dialog, err := createDialog()
	if err != nil {
		return Selection{}, err
	}
	defer release(dialog)
	if err = configure(dialog, request); err != nil {
		return Selection{}, err
	}
	if err = contextCause(ctx); err != nil {
		return Selection{}, err
	}
	hr, watcherErr := runModal(ctx, dialog, owner)
	if watcherErr != nil {
		return Selection{}, watcherErr
	}
	if uint32(hr) == hresultCancelled {
		return Selection{Cancelled: true}, nil
	}
	if failed(hr) {
		if err = contextCause(ctx); err != nil {
			return Selection{}, err
		}
		return Selection{}, hresultRefusal("show", hr)
	}
	path, err := readResult(dialog)
	if err != nil {
		return Selection{}, err
	}
	chosen, err := validateChosenForPurpose(path, request.Purpose)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Path: chosen}, nil
}

// configure sets the options, title, type filter and starting folder this host
// owns. The operator chooses a file that already exists; nothing is created.
func configure(dialog unsafe.Pointer, request Request) error {
	var options uint32
	if hr := comCall(dialog, 10, uintptr(unsafe.Pointer(&options))); failed(hr) {
		return hresultRefusal("read options", hr)
	}
	options |= fosForceFileSystem | fosPathMustExist | fosFileMustExist | fosNoChangedir
	if hr := comCall(dialog, 9, uintptr(options)); failed(hr) {
		return hresultRefusal("set options", hr)
	}
	if err := setFileTypes(dialog, request.Purpose.filters()); err != nil {
		return err
	}
	if err := setTitle(dialog, request.Purpose.title()); err != nil {
		return err
	}
	initial := request.Initial
	if !validInitialDirectory(initial) {
		initial = defaultInitialDirectory(request.Purpose)
	}
	if !validInitialDirectory(initial) {
		return nil
	}
	item, err := createShellItem(initial)
	if err != nil {
		// Where the dialog opens is advisory: keep the picker usable.
		return nil
	}
	defer release(item)
	if hr := comCall(dialog, 12, uintptr(item)); failed(hr) {
		return hresultRefusal("set folder", hr)
	}
	return nil
}

// readResult reads the one selected item's filesystem path.
func readResult(dialog unsafe.Pointer) (string, error) {
	var result unsafe.Pointer
	if hr := comCall(dialog, 20, uintptr(unsafe.Pointer(&result))); failed(hr) {
		return "", hresultRefusal("read result", hr)
	}
	defer release(result)
	raw, err := displayName(result)
	if err != nil {
		return "", err
	}
	return raw, nil
}
