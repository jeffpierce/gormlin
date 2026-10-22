//go:build windows

package cef

/*
#include <stdlib.h>
*/
import "C"

import (
	"io/fs"

	"github.com/jeffpierce/gormlin/internal/assets"
)

//export goCefMenuFont
func goCefMenuFont(bodyOut **C.uchar, lengthOut *C.int) C.int {
	if bodyOut == nil || lengthOut == nil {
		return -1
	}
	matches, err := fs.Glob(assets.Bundle(), "assets/Inter-400-*.ttf")
	if err != nil || len(matches) != 1 {
		return -2
	}
	body, err := fs.ReadFile(assets.Bundle(), matches[0])
	if err != nil || len(body) == 0 || len(body) > 4<<20 {
		return -3
	}
	mem := C.CBytes(body)
	if mem == nil {
		return -4
	}
	*bodyOut = (*C.uchar)(mem)
	*lengthOut = C.int(len(body))
	return 1
}
