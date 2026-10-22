//go:build linux

#include "shim_linux_private.h"

int shim_window_readback(int handle, shim_window_readback_t* out) {
  return shim_linux_readback(handle, out);
}
