//go:build windows && cgo

package capture

import (
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// A caller may already be on an STA. WGC must initialize MTA elsewhere
// without changing the caller's apartment.
func TestCaptureThreadIsSeparateFromInitializedSTA(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	caller := windows.GetCurrentThreadId()
	var worker uint32
	var apartmentErr error
	_, err := onCaptureThread(func() (Result, *Error) {
		worker = windows.GetCurrentThreadId()
		apartmentErr = windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
		if apartmentErr == nil {
			windows.CoUninitialize()
		}
		return Result{}, nil
	})
	if err != nil || apartmentErr != nil || worker == caller || worker == 0 {
		t.Fatalf("capture thread did not obtain independent MTA: caller=%d worker=%d apartment=%v err=%v", caller, worker, apartmentErr, err)
	}
}
