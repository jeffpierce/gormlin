//go:build windows && cgo

package computeruse

/*
#include <windows.h>
*/
import "C"

func nativeOptionalBool(present, value C.int) *bool {
	if present == 0 {
		return nil
	}
	b := value != 0
	return &b
}

func nativeOptionalInt(present C.int, value int) *int {
	if present == 0 {
		return nil
	}
	return &value
}
