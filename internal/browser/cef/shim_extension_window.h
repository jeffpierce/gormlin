#ifndef GORMLIN_SHIM_EXTENSION_WINDOW_H
#define GORMLIN_SHIM_EXTENSION_WINDOW_H
#include <stdint.h>
enum {
  SHIM_EXTENSION_WAIT = 0,
  SHIM_EXTENSION_READY = 1,
  SHIM_EXTENSION_PROFILE_MISMATCH = -1,
  SHIM_EXTENSION_WINDOW_UNAVAILABLE = -2,
  SHIM_EXTENSION_SOURCE_CLOSED = -3,
  SHIM_EXTENSION_ADDRESS_UNSUPPORTED = -4,
  SHIM_EXTENSION_SOURCE_CHANGED = -5,
  SHIM_EXTENSION_HOST_CLOSING = -6,
  SHIM_EXTENSION_RESTORE_FAILED = -7,
  SHIM_EXTENSION_UNTOUCHED = -8,
  SHIM_EXTENSION_CONTEXT_UNAVAILABLE = -9,
  SHIM_EXTENSION_SHELL_UNAVAILABLE = -10,
  SHIM_EXTENSION_CLOSE_FAILED = -11
};
int shim_extension_window_probe(uint64_t key, unsigned short* url, int capacity,
                               int* length, int* hide_ms);
int shim_extension_window_finish(uint64_t key, const unsigned short* url, int length);
#endif
