//go:build (!windows && !darwin && !linux) || (!linux && !cgo)

package capture

import (
	"context"
	"encoding/json"
	"io"
)

func Capture(context.Context, uintptr, uint32) (Result, error) {
	return Result{}, &Error{Code: "unsupported", Stage: "native_cgo_required"}
}
func WorkerMain(args []string, stdin io.Reader, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != workerArg {
		return false, 0
	}
	if len(args) != 1 {
		return true, 2
	}
	_ = json.NewEncoder(stdout).Encode(response{Version: 1, Error: &Error{Code: "unsupported", Stage: "native_cgo_required"}})
	return true, 1
}
