//go:build darwin && cgo

package computeruse

/*
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework ApplicationServices -framework CoreGraphics -framework ScreenCaptureKit -framework CoreMedia -framework CoreVideo -framework CoreImage -framework ImageIO -framework UniformTypeIdentifiers
#include <stdlib.h>
#include "native_mac.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

func NativeAvailable() bool { return true }

func ExecuteNative(req Request) Response {
	body, err := json.Marshal(req)
	if err != nil {
		return Response{Cause: "native_request_encode_failed"}
	}
	input := C.CString(string(body))
	defer C.free(unsafe.Pointer(input))
	output := C.cu_mac_execute_json(input)
	if output == nil {
		return Response{Cause: "native_response_unavailable"}
	}
	defer C.cu_mac_free(unsafe.Pointer(output))
	var response Response
	if err := json.Unmarshal([]byte(C.GoString(output)), &response); err != nil {
		return Response{Cause: "native_response_invalid", Message: errors.New("macOS native helper returned an invalid response").Error()}
	}
	if isWindowManagement(req.Action) {
		return FinishWindowAction(req, response)
	}
	if response.OK && mayHaveEffect(req.Action) {
		response.EffectPossible = true
	}
	return response
}
