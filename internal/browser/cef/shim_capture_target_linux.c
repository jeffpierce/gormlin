//go:build linux

#include "shim_linux_private.h"

int shim_capture_target(int handle, shim_capture_target_t* out) {
  return shim_linux_capture_target(handle, out);
}
