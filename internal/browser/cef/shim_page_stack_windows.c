//go:build windows

#include "shim_internal.h"

extern void goCefPageStackRepair(int handle, unsigned long long page,
                                unsigned long long shell_renderer, int restored,
                                unsigned int error);

/* Both fields belong to the CEF UI thread and describe the last shown page.
 * Popups outside the shell's child hierarchy are independently stacked. */
static int visible_handle;
static HWND visible_page;
static ULONGLONG retry_after;

void shim_page_stack_visibility(int handle, HWND hwnd, int show) {
  if (!show) {
    if (visible_handle != handle) return;
    visible_handle = 0;
    visible_page = NULL;
    return;
  }
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !shim_kind_is_page(slot->context_kind) ||
      GetParent(hwnd) != (HWND)(ULONG_PTR)shim_views_window_handle())
    return;
  if (visible_handle != handle || visible_page != hwnd) retry_after = 0;
  visible_handle = handle;
  visible_page = hwnd;
}

/* The shell Chromium renderer can raise its child after CEF work, without a
 * new shell geometry event. Bring the presented page just above that renderer,
 * preserving unrelated siblings and leaving focus and the page region alone. */
void shim_page_stack_reconcile(void) {
  HWND page = visible_page;
  if (!page || !IsWindowVisible(page)) return;
  HWND shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  if (!shell || GetParent(page) != shell) return;
  HWND renderer = FindWindowExW(shell, NULL, L"Chrome_RenderWidgetHostHWND", NULL);
  if (!renderer || !IsWindowVisible(renderer)) return;
  HWND sibling = GetWindow(page, GW_HWNDPREV);
  while (sibling && sibling != renderer) sibling = GetWindow(sibling, GW_HWNDPREV);
  if (!sibling) {
    retry_after = 0;
    return;
  }
  ULONGLONG now = GetTickCount64();
  if (now < retry_after) return;
  HWND insert_after = GetWindow(renderer, GW_HWNDPREV);
  SetLastError(0);
  int applied = SetWindowPos(page, insert_after ? insert_after : HWND_TOP,
      0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOOWNERZORDER);
  unsigned int error = applied ? 0 : GetLastError();
  int restored = applied && GetWindow(page, GW_HWNDNEXT) == renderer;
  retry_after = restored ? 0 : now + 1000;
  goCefPageStackRepair(visible_handle, (unsigned long long)(ULONG_PTR)page,
                       (unsigned long long)(ULONG_PTR)renderer, restored, error);
}
