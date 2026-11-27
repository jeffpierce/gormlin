#include <windows.h>
#include <stdio.h>
#include "shim_extension_window_win.h"

/* Standalone Win32 regression. Use a private desktop so the test never takes
 * the operator's keyboard focus. Link the production guard, without CEF. */
static int failures, closed_count;
static shim_extension_visibility_t final_visibility;

static void check(int ok, const char* condition) {
  if (!ok) {
    fprintf(stderr, "%s failed (Win32 error %lu)\n", condition, GetLastError());
    ++failures;
  }
}

void goCefExtensionWindowGuardFailed(int id, int operation, unsigned long cause) {
  fprintf(stderr, "guard failure: browser=%d operation=%d error=%lu\n", id, operation, cause);
  ++failures;
}

void goCefExtensionWindowVisibilityClosed(int id, shim_extension_visibility_t* visibility) {
  check(id == 7, "closed receipt browser ID");
  final_visibility = *visibility;
  ++closed_count;
}

static HWND make_window(HWND owner) {
  return CreateWindowExW(0, L"STATIC", L"Extension guard witness", WS_POPUP,
                         0, 0, 160, 120, owner, NULL, GetModuleHandleW(NULL), NULL);
}

static void show(HWND window) {
  check(SetWindowPos(window, NULL, 0, 0, 0, 0,
        SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW),
        "request show");
}

int main(void) {
  HDESK original = GetThreadDesktop(GetCurrentThreadId());
  WCHAR name[64];
  swprintf(name, 64, L"GormlinGuardWitness-%lu", GetCurrentProcessId());
  HDESK desktop = CreateDesktopW(name, NULL, NULL, 0, GENERIC_ALL, NULL);
  if (!desktop || !SetThreadDesktop(desktop)) {
    check(0, "open private test desktop");
    if (desktop) CloseDesktop(desktop);
    return 1;
  }

  HWND fallback = make_window(NULL);
  HWND closing = make_window(NULL);
  shim_extension_win_guard_t* fallback_guard = shim_extension_win_guard_arm(fallback, 6);
  shim_extension_win_guard_t* closing_guard = shim_extension_win_guard_arm(closing, 7);
  check(fallback_guard && closing_guard, "arm both guards");
  if (fallback_guard && closing_guard) {
    /* Chromium's first show was suppressed even though the later hide
     * failed to establish that Gormlin hid this window. */
    HWND owned = make_window(fallback);
    check(owned != NULL, "create owned top-level window");
    show(fallback);
    show(owned);
    check(!IsWindowVisible(fallback) && !IsWindowVisible(owned), "first show suppressed before fallback");
    SetFocus(fallback);
    shim_extension_visibility_t suppressed = {0};
    shim_extension_win_guard_read(fallback_guard, &suppressed);
    check(GetFocus() != fallback && suppressed.blocked_focus_count > 0, "focus suppressed before fallback");
    check(shim_extension_win_guard_allow_show(fallback_guard, fallback),
          "fallback still identifies its exact guarded window");
    shim_extension_win_guard_release(fallback_guard);
    fallback_guard = NULL;
    show(fallback);
    show(owned);
    check(IsWindowVisible(fallback) && IsWindowVisible(owned), "fallback source and owned window can be shown");
    check(!GetPropW(fallback, L"Gormlin.ExtensionWindowObserver") &&
          !GetPropW(owned, L"Gormlin.ExtensionWindowObserver"), "fallback observers detached");
    SetFocus(fallback);
    check(GetFocus() == fallback, "fallback source accepts keyboard focus");
    DestroyWindow(fallback);
    fallback = NULL;
    check(closed_count == 0, "fallback observer was detached");

    shim_extension_visibility_t before = {0};
    shim_extension_win_guard_read(closing_guard, &before);
    show(closing);
    check(!IsWindowVisible(closing), "adoption guard still suppresses another window");
    shim_extension_win_guard_release(closing_guard);
    closing_guard = NULL;
    DestroyWindow(closing);
    closing = NULL;
    check(closed_count == 1 && final_visibility.window_count == 1 &&
          final_visibility.visible_ms == 0 && final_visibility.native_visibility_observed &&
          final_visibility.first_show_tick_ms == 0 &&
          final_visibility.blocked_show_count > before.blocked_show_count,
          "final receipt includes attempted shows after the pre-close sample");
  }
  if (fallback) DestroyWindow(fallback);
  if (closing) DestroyWindow(closing);
  shim_extension_win_guard_release(fallback_guard);
  shim_extension_win_guard_release(closing_guard);
  check(SetThreadDesktop(original), "restore original desktop");
  CloseDesktop(desktop);
  if (!failures) puts("PASS: fallback show and focus; independent adoption guard; final close receipt");
  return failures ? 1 : 0;
}
