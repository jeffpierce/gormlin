//go:build linux

#include <glib.h>

int shim_glib_dispatch(int max_iterations) {
  if (max_iterations <= 0) return 0;
  if (max_iterations > 16) max_iterations = 16;
  int dispatched = 0;
  while (dispatched < max_iterations &&
         g_main_context_iteration(NULL, FALSE)) {
    ++dispatched;
  }
  return dispatched;
}
