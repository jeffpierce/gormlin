//go:build darwin

package nativeui

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework Cocoa
#include <stdint.h>
#include <stdlib.h>
void* mac_picker_start(uintptr_t owner, int directories, const char* title,
                       const char* initial);
int mac_picker_poll(void* task, const char** path);
void mac_picker_cancel(void* task);
void mac_picker_free(void* task);
*/
import "C"

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Choose opens an NSOpenPanel sheet owned by Gormlin's live CEF window.
// Extensionless macOS executables remain visible; validateChosen then checks
// that the selected path is an existing regular file rather than a symlink.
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
	path, cancelled, err := pickPath(ctx, owner, request.Purpose.title(), initial, false)
	if err != nil {
		return Selection{}, err
	}
	if cancelled {
		return Selection{Cancelled: true}, nil
	}
	chosen, err := validateChosenForPurpose(path, request.Purpose)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Path: chosen}, nil
}

// ChooseDirectory is the AppKit dialog seam used by onboarding's folderpicker.
// The caller validates that the selected path still names an existing folder.
func ChooseDirectory(ctx context.Context, owner uintptr, initial string) (string, bool, error) {
	if err := contextCause(ctx); err != nil {
		return "", true, err
	}
	if !validInitialDirectory(initial) {
		initial = ""
	}
	return pickPath(ctx, owner, "Choose a workspace folder", initial, true)
}

func pickPath(ctx context.Context, owner uintptr, title, initial string,
	directories bool) (string, bool, error) {
	if owner == 0 {
		return "", false, pickError("owner", seam.RefusalDependencyUnavailable, ErrInvalidOwner)
	}
	cTitle := C.CString(title)
	cInitial := C.CString(initial)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cInitial))
	mode := C.int(0)
	if directories {
		mode = 1
	}
	task := C.mac_picker_start(C.uintptr_t(owner), mode, cTitle, cInitial)
	if task == nil {
		return "", false, pickError("open", seam.RefusalDependencyUnavailable,
			errors.New("nativeui: could not schedule macOS picker"))
	}
	defer C.mac_picker_free(task)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var raw *C.char
		status := int(C.mac_picker_poll(task, (**C.char)(unsafe.Pointer(&raw))))
		if status != 0 {
			if ctx.Err() != nil {
				return "", true, contextCause(ctx)
			}
			switch status {
			case 1:
				return C.GoString(raw), false, nil
			case 2:
				return "", true, nil
			case 3:
				return "", false, pickError("owner", seam.RefusalDependencyUnavailable, ErrInvalidOwner)
			default:
				return "", false, pickError("open", seam.RefusalDependencyUnavailable,
					errors.New("nativeui: macOS file dialog failed"))
			}
		}
		select {
		case <-ctx.Done():
			C.mac_picker_cancel(task)
			return "", true, contextCause(ctx)
		case <-ticker.C:
		}
	}
}
