//go:build windows

#include "shim_internal.h"
#include "shim_presentation_trace.h"

extern void goCefPresentationWin32Failure(int handle, char* step, uintptr_t hwnd,
                                          unsigned int error);

void shim_report_presentation_failure(int handle, const char* step, HWND hwnd) {
  DWORD error = GetLastError();
  goCefPresentationWin32Failure(handle, (char*)step, (uintptr_t)hwnd, error);
  SetLastError(error);
}

/* All probes run on the CEF UI thread and only read native state. */
static void failure(shim_presentation_failures_t* failures, const char* step,
                    HWND hwnd, DWORD error) {
  /* One snapshot has at most 3 * 6 window reads and 4 sibling reads.
   * A click has at most 7 reads. */
  shim_presentation_failure_t* entry = &failures->entries[failures->count++];
  entry->step = step;
  entry->hwnd = (uintptr_t)hwnd;
  entry->error = error;
}

static HWND shell_window(void) {
  return (HWND)(ULONG_PTR)shim_views_window_handle();
}

static int map_to_shell(HWND shell, POINT* points, UINT count,
                        shim_presentation_failures_t* errors) {
  if (!shell) {
    failure(errors, "MapWindowPoints(shell unavailable)", shell, ERROR_INVALID_WINDOW_HANDLE);
    return 0;
  }
  SetLastError(0);
  if (MapWindowPoints(NULL, shell, points, count) != 0) return 1;
  DWORD error = GetLastError();
  if (error == 0) return 1; /* No translation needed. */
  failure(errors, "MapWindowPoints(screen to shell client)", shell, error);
  return 0;
}

static void read_window(HWND hwnd, HWND shell, shim_presentation_window_t* out,
                        const char* lookup, shim_presentation_failures_t* errors) {
  out->hwnd = (uintptr_t)hwnd;
  if (!hwnd) {
    failure(errors, lookup, hwnd, ERROR_INVALID_WINDOW_HANDLE);
    return;
  }

  if (GetWindowRect(hwnd, &out->window))
    out->window_ok = map_to_shell(shell, (POINT*)&out->window, 2, errors);
  else
    failure(errors, "GetWindowRect", hwnd, GetLastError());
  out->client_ok = GetClientRect(hwnd, &out->client);
  if (!out->client_ok) failure(errors, "GetClientRect", hwnd, GetLastError());

  /* FALSE is state for both of these APIs. GetWindowRect/GetClientRect
   * above make a stale HWND distinguishable from a hidden window. */
  out->visible = IsWindowVisible(hwnd);
  out->iconic = IsIconic(hwnd);
  SetLastError(0);
  out->style = GetWindowLongPtrW(hwnd, GWL_STYLE);
  DWORD error = out->style ? 0 : GetLastError();
  out->style_ok = error == 0;
  if (error) failure(errors, "GetWindowLongPtrW(GWL_STYLE)", hwnd, error);

  SetLastError(0);
  out->region_type = GetWindowRgnBox(hwnd, &out->region);
  error = out->region_type == ERROR ? GetLastError() : 0;
  /* ERROR can mean no explicit region (SetWindowRgn with NULL). */
  if (error) {
    failure(errors, "GetWindowRgnBox", hwnd, error);
    out->region_type = -1;
  }
}

static void read_identity(HWND hwnd, shim_presentation_identity_t* out,
                          shim_presentation_failures_t* errors) {
  out->hwnd = (uintptr_t)hwnd;
  if (hwnd && !GetClassNameW(hwnd, out->class_name, ARRAYSIZE(out->class_name)))
    failure(errors, "GetClassNameW", hwnd, GetLastError());
}

static void read_sibling(HWND page, UINT direction, const char* step,
                         shim_presentation_identity_t* out,
                         shim_presentation_failures_t* errors) {
  SetLastError(0);
  HWND sibling = GetWindow(page, direction);
  if (!sibling) {
    DWORD error = GetLastError();
    if (error) failure(errors, step, page, error);
  }
  read_identity(sibling, out, errors);
}

void shim_read_presentation(int handle, shim_presentation_snapshot_t* out) {
  HWND page = (HWND)(ULONG_PTR)shim_get_hwnd(handle);
  HWND shell = shell_window();
  read_window(page, shell, &out->page, "resolve page HWND", &out->failures);
  read_window(shell, shell, &out->shell, "resolve shell HWND", &out->failures);
  /* Same direct child the page stack code checks. It can be absent during
   * shell renderer replacement. A null HWND in the receipt exposes that. */
  if (shell) {
    SetLastError(0);
    HWND renderer = FindWindowExW(shell, NULL, L"Chrome_RenderWidgetHostHWND", NULL);
    DWORD error = renderer ? 0 : GetLastError();
    if (renderer)
      read_window(renderer, shell, &out->shell_renderer, "resolve shell renderer HWND", &out->failures);
    else if (error)
      failure(&out->failures, "FindWindowExW(shell renderer)", shell, error);
  }
  if (page) {
    read_sibling(page, GW_HWNDPREV, "GetWindow(GW_HWNDPREV)", &out->previous, &out->failures);
    read_sibling(page, GW_HWNDNEXT, "GetWindow(GW_HWNDNEXT)", &out->next, &out->failures);
  }
}

int shim_presentation_client_point(POINT* point, shim_presentation_failures_t* failures) {
  return map_to_shell(shell_window(), point, 1, failures);
}

static void read_hit(HWND hwnd, HWND shell, shim_presentation_hit_t* out,
                     shim_presentation_failures_t* errors) {
  read_identity(hwnd, &out->window, errors);
  if (!hwnd) return; /* WindowFromPoint can legitimately find no window. */
  SetLastError(0);
  HWND root = GetAncestor(hwnd, GA_ROOT);
  if (!root) failure(errors, "GetAncestor(GA_ROOT)", hwnd, GetLastError());
  read_identity(root, &out->root, errors);
  if (shell && (hwnd == shell || root == shell || IsChild(shell, hwnd)))
    out->role = SHIM_HIT_SHELL;
}

static int page_target(HWND page, uintptr_t hwnd) {
  return page && hwnd && (page == (HWND)hwnd || IsChild(page, (HWND)hwnd));
}

void shim_read_presentation_click(uintptr_t recipient, POINT point, shim_presentation_click_t* out) {
  HWND shell = shell_window();
  read_hit((HWND)recipient, shell, &out->receiver, &out->failures);
  read_hit(WindowFromPoint(point), shell, &out->point_hit, &out->failures);
  /* Page descendants also have the shell root in the normal split layout. */
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    if (!slot || slot->retiring || !slot->browser || !shim_kind_is_page(slot->context_kind)) continue;
    HWND page = (HWND)(ULONG_PTR)shim_get_hwnd(handle);
    if (page_target(page, out->receiver.window.hwnd)) {
      out->receiver.role = SHIM_HIT_PAGE;
      out->receiver.page_handle = handle;
    }
    if (page_target(page, out->point_hit.window.hwnd)) {
      out->point_hit.role = SHIM_HIT_PAGE;
      out->point_hit.page_handle = handle;
    }
  }
}
