//go:build (!windows && !darwin && !linux) || (!cgo && (windows || darwin))

package computeruse

func NativeAvailable() bool { return false }

func ExecuteNative(Request) Response {
	return Response{Cause: "native_computer_use_unsupported_on_this_platform"}
}
