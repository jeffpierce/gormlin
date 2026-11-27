#ifndef GORMLIN_SHIM_EXTENSION_WINDOW_WIN_H
#define GORMLIN_SHIM_EXTENSION_WINDOW_WIN_H

#include "shim_extension_window.h"

enum {
  SHIM_EXTENSION_GUARD_ARM = 1,
  SHIM_EXTENSION_GUARD_OWNED_WINDOW,
  SHIM_EXTENSION_GUARD_STOP,
  SHIM_EXTENSION_GUARD_DETACH
};

typedef struct shim_extension_win_guard shim_extension_win_guard_t;
shim_extension_win_guard_t* shim_extension_win_guard_arm(HWND hwnd, int browser_id);
int shim_extension_win_guard_allow_show(shim_extension_win_guard_t* guard, HWND hwnd);
void shim_extension_win_guard_release(shim_extension_win_guard_t* guard);
void shim_extension_win_guard_read(shim_extension_win_guard_t* guard, shim_extension_visibility_t* out);

#endif
