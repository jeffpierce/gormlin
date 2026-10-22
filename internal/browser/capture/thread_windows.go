//go:build windows && cgo

package capture

import "runtime"

// WGC initializes an MTA on a dedicated worker thread. CEF owns its UI
// thread separately; capture never changes that thread's COM apartment.
func onCaptureThread(fn func() (Result, *Error)) (Result, *Error) {
	type outcome struct {
		result Result
		err    *Error
	}
	result := make(chan outcome, 1)
	go func() {
		runtime.LockOSThread()
		// Deliberately never unlock: when this goroutine exits, Go retires its OS
		// thread. Native initialization/cleanup cannot contaminate a runtime thread
		// reused by CEF or unrelated code.
		value, err := fn()
		result <- outcome{value, err}
	}()
	value := <-result
	return value.result, value.err
}
