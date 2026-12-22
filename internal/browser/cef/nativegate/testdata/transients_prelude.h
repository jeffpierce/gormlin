/* What shim_lifecycle_window.c and shim_secure_transients_windows.c need from
 * shim_internal.h, without the CEF SDK. */
#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "shim_lifecycle.h"

typedef struct shim_lifecycle_browser {
  struct shim_lifecycle_browser* next;
  uint64_t profile;
  int created, retired;
  LONG envelope_released;
} shim_lifecycle_browser_t;

static shim_lifecycle_browser_t* shim_lifecycle_browsers;
static int shim_lifecycle_phase = SHIM_LIFE_RUNNING;
static void shim_lifecycle_changed(void) {}
static LONG shim_life_atomic_load(LONG* p) { return *p; }
void shim_secure_surface_receipt(char*, char*, char*, uint64_t, int, int);
