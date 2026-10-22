//go:build (!windows && !darwin) || !cgo

package computeruse

func NativeAvailable() bool { return false }

func ExecuteNative(Request) Response {
	return Response{Cause: "native_computer_use_unsupported_on_this_platform"}
}
