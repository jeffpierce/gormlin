//go:build darwin

package browser

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>
static int gormlin_cursor_position(double* x, double* y) {
  CGEventRef event = CGEventCreate(NULL);
  if (event == NULL) return 0;
  CGPoint point = CGEventGetLocation(event);
  CFRelease(event);
  *x = point.x;
  *y = point.y;
  return 1;
}
*/
import "C"

import "errors"

// getCursorPos reads the physical cursor without moving it. CEF's injected
// browser input uses a separate host path; this is a before/after witness.
func getCursorPos() (x, y int, err error) {
	var px, py C.double
	if C.gormlin_cursor_position(&px, &py) == 0 {
		return 0, 0, errors.New("CoreGraphics cursor position unavailable")
	}
	return int(px), int(py), nil
}
