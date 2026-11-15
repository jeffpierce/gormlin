//go:build windows || darwin || linux

package cef

// Callback ownership is independent of transport start and setting readback.
type PagePermissionCallbackState string

const (
	PagePermissionCallbackHeld     PagePermissionCallbackState = "held"
	PagePermissionCallbackConsumed PagePermissionCallbackState = "consumed"
	PagePermissionCallbackGone     PagePermissionCallbackState = "gone"
	PagePermissionCallbackUnknown  PagePermissionCallbackState = "unknown"
)

type PagePermissionAnswerObservation struct {
	Callback        PagePermissionCallbackState
	NativeReturned  bool
	NativeResult    int
	ShadowConfirmed bool
}

func (o *PagePermissionAnswerObservation) nativeResult(result int) {
	o.NativeReturned, o.NativeResult = true, result
	switch result {
	case 0:
		o.Callback = PagePermissionCallbackGone
	case 1, -2, -5:
		o.Callback = PagePermissionCallbackConsumed
	default:
		o.Callback = PagePermissionCallbackHeld
	}
}
