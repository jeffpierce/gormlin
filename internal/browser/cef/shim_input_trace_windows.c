//go:build windows

#include "shim_internal.h"
#include "shim_views_private.h"

/* Input-route receipts (input_trace_windows.go): names the browser a native
 * input message is addressed to. Read-only: it never edits or forwards the
 * message. Returns the role shared with input_trace.go (0 none, 1 shell,
 * 2 page, 3 another window) and the shim handle through *handle_out. Host
 * thread only, like the slot table it reads. */
/* MSG.time is on this clock (milliseconds, wraps every 49.7 days). */
unsigned int shim_input_trace_ticks(void) { return (unsigned int)GetTickCount(); }

int shim_input_trace_target(unsigned long long native, int* handle_out) {
  HWND target = (HWND)(ULONG_PTR)native;
  HWND shell;
  int handle;
  *handle_out = 0;
  if (target == NULL) return 0;
  for (handle = shim_table_next(0); handle; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    HWND content;
    if (!slot || slot->retiring || !shim_kind_is_page(slot->context_kind) || !slot->browser)
      continue;
    content = (HWND)(ULONG_PTR)shim_get_hwnd(handle);
    if (content != NULL && (target == content || IsChild(content, target))) {
      *handle_out = handle;
      return 2;
    }
  }
  shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  if (shell != NULL && (target == shell || IsChild(shell, target))) {
    *handle_out = g_shell_handle > 0 ? g_shell_handle : 0;
    return 1;
  }
  return 3;
}
