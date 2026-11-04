//go:build linux

#include "shim_internal.h"

/* X11 has no per-window capture exclusion; the host reports it unsupported. */
int shim_capture_exclusion_set(int on, unsigned int* readback, unsigned int* native_error) {
  (void)on;
  *readback = 0;
  *native_error = 0;
  return -1;
}
