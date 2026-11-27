//go:build windows

#include <windows.h>
#include <commctrl.h>
#include <stdlib.h>
#include "shim_extension_window_win.h"

typedef struct window_observer window_observer_t;

struct shim_extension_win_guard {
  window_observer_t* windows;
  int refs;
  int suppress, browser_id;
  unsigned int visible_windows;
  ULONGLONG visible_since;
  shim_extension_visibility_t receipt;
};

static const WCHAR observer_property[] = L"Gormlin.ExtensionWindowObserver";
static HHOOK message_hook, activation_hook;
static int observed_windows;
extern void goCefExtensionWindowGuardFailed(int, int, unsigned long);
extern void goCefExtensionWindowVisibilityClosed(int, shim_extension_visibility_t*);
static LRESULT CALLBACK observe_window(HWND, UINT, WPARAM, LPARAM, UINT_PTR, DWORD_PTR);

/* Store visibility per HWND, including HWNDs destroyed before adoption. */
struct window_observer {
  window_observer_t* next;
  shim_extension_win_guard_t* guard;
  HWND hwnd;
  int visible;
};

static shim_extension_win_guard_t* window_guard(HWND hwnd) {
  window_observer_t* observer = GetPropW(hwnd, observer_property);
  return observer ? observer->guard : NULL;
}

static shim_extension_win_guard_t* owning_guard(HWND hwnd) {
  for (HWND root = GetAncestor(hwnd, GA_ROOT); root; root = GetWindow(root, GW_OWNER)) {
    shim_extension_win_guard_t* guard = window_guard(root);
    if (guard) return guard;
  }
  return NULL;
}

static int visible_interval_ms(ULONGLONG start) {
  ULONGLONG elapsed = GetTickCount64() - start;
  return elapsed ? (int)elapsed : 1;  /* A same-tick show is still visible. */
}

static void record_visibility(window_observer_t* observer, int visible) {
  visible = !!visible;
  if (observer->visible == visible) return;
  observer->visible = visible;
  shim_extension_win_guard_t* guard = observer->guard;
  if (visible) {
    ++guard->visible_windows;
    if (guard->visible_windows == 1) {
      guard->visible_since = GetTickCount64();
      if (!guard->receipt.first_show_tick_ms)
        guard->receipt.first_show_tick_ms = guard->visible_since;
    }
  } else {
    --guard->visible_windows;
    if (!guard->visible_windows)
      guard->receipt.visible_ms += visible_interval_ms(guard->visible_since);
  }
}

static void stop_hooks(int browser_id) {
  if (message_hook) {
    if (UnhookWindowsHookEx(message_hook)) message_hook = NULL;
    else goCefExtensionWindowGuardFailed(browser_id, SHIM_EXTENSION_GUARD_STOP, GetLastError());
  }
  if (activation_hook) {
    if (UnhookWindowsHookEx(activation_hook)) activation_hook = NULL;
    else goCefExtensionWindowGuardFailed(browser_id, SHIM_EXTENSION_GUARD_STOP, GetLastError());
  }
}

void shim_extension_win_guard_release(shim_extension_win_guard_t* guard) {
  if (guard && !--guard->refs) free(guard);
}

static void drop_observer(window_observer_t** at, int destroyed) {
  window_observer_t* observer = *at;
  shim_extension_win_guard_t* guard = observer->guard;
  *at = observer->next;
  RemovePropW(observer->hwnd, observer_property);
  record_visibility(observer, 0);
  free(observer);
  if (destroyed && guard->suppress && !guard->windows)
    goCefExtensionWindowVisibilityClosed(guard->browser_id, &guard->receipt);
  if (!--observed_windows) stop_hooks(guard->browser_id);
  shim_extension_win_guard_release(guard);
}

static LRESULT CALLBACK observe_window(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp,
                                       UINT_PTR id, DWORD_PTR ref) {
  window_observer_t* observer = (window_observer_t*)ref;
  shim_extension_win_guard_t* guard = observer->guard;
  if (msg == WM_WINDOWPOSCHANGING && guard->suppress) {
    WINDOWPOS* pos = (WINDOWPOS*)lp;
    if (pos->flags & SWP_SHOWWINDOW) ++guard->receipt.blocked_show_count;
    pos->flags &= ~SWP_SHOWWINDOW;
    pos->flags |= SWP_NOACTIVATE | SWP_NOZORDER | SWP_NOOWNERZORDER;
  } else if (msg == WM_WINDOWPOSCHANGED) {
    record_visibility(observer, IsWindowVisible(hwnd));
  } else if (msg == WM_NCDESTROY) {
    RemoveWindowSubclass(hwnd, observe_window, id);
    window_observer_t** at = &guard->windows;
    while (*at != observer) at = &(*at)->next;
    drop_observer(at, 1);
  }
  return DefSubclassProc(hwnd, msg, wp, lp);
}

static int track_window(shim_extension_win_guard_t* guard, HWND hwnd) {
  if (window_guard(hwnd)) return 1;
  window_observer_t* observer = calloc(1, sizeof(*observer));
  if (!observer) {
    SetLastError(ERROR_NOT_ENOUGH_MEMORY);
    return 0;
  }
  observer->guard = guard;
  observer->hwnd = hwnd;
  SetLastError(ERROR_SUCCESS);
  if (!SetPropW(hwnd, observer_property, observer) ||
      !SetWindowSubclass(hwnd, observe_window, 0, (DWORD_PTR)observer)) {
    DWORD cause = GetLastError();
    RemovePropW(hwnd, observer_property);
    free(observer);
    SetLastError(cause ? cause : ERROR_GEN_FAILURE);
    return 0;
  }
  observer->next = guard->windows;
  guard->windows = observer;
  ++guard->refs;
  ++observed_windows;
  ++guard->receipt.window_count;
  record_visibility(observer, IsWindowVisible(hwnd));
  return 1;
}

static LRESULT CALLBACK window_message(int code, WPARAM wp, LPARAM lp) {
  if (code >= 0) {
    CWPSTRUCT* msg = (CWPSTRUCT*)lp;
    if ((msg->message == WM_CREATE || msg->message == WM_SHOWWINDOW ||
         msg->message == WM_WINDOWPOSCHANGING) &&
        GetAncestor(msg->hwnd, GA_ROOT) == msg->hwnd && !window_guard(msg->hwnd)) {
      shim_extension_win_guard_t* guard = owning_guard(GetWindow(msg->hwnd, GW_OWNER));
      if (guard && guard->suppress && !track_window(guard, msg->hwnd)) {
        DWORD cause = GetLastError();
        if (guard->receipt.native_visibility_observed)
          goCefExtensionWindowGuardFailed(guard->browser_id, SHIM_EXTENSION_GUARD_OWNED_WINDOW, cause);
        guard->receipt.native_visibility_observed = 0;
      }
    }
  }
  return CallNextHookEx(NULL, code, wp, lp);
}

static LRESULT CALLBACK window_activation(int code, WPARAM wp, LPARAM lp) {
  if (code == HCBT_ACTIVATE || code == HCBT_SETFOCUS) {
    shim_extension_win_guard_t* guard = owning_guard((HWND)wp);
    if (guard && guard->suppress) {
      ++guard->receipt.blocked_focus_count;
      return 1;
    }
  } else if (code == HCBT_CREATEWND) {
    CBT_CREATEWNDW* create = (CBT_CREATEWNDW*)lp;
    CREATESTRUCTW* params = create->lpcs;
    if ((params->style & WS_VISIBLE) && !(params->style & WS_CHILD)) {
      shim_extension_win_guard_t* guard = owning_guard(params->hwndParent);
      if (guard && guard->suppress) {
        params->style &= ~WS_VISIBLE;
        ++guard->receipt.blocked_show_count;
      }
    }
  }
  return CallNextHookEx(NULL, code, wp, lp);
}

shim_extension_win_guard_t* shim_extension_win_guard_arm(HWND hwnd, int browser_id) {
  HWND root = GetAncestor(hwnd, GA_ROOT);
  shim_extension_win_guard_t* guard = window_guard(root);
  if (guard) {
    ++guard->refs;
    return guard;
  }
  if (!root || GetWindowThreadProcessId(root, NULL) != GetCurrentThreadId()) {
    SetLastError(ERROR_INVALID_WINDOW_HANDLE);
    return NULL;
  }
  guard = calloc(1, sizeof(*guard));
  if (!guard) {
    SetLastError(ERROR_NOT_ENOUGH_MEMORY);
    return NULL;
  }
  /* OnAfterCreated hands us the HWND before Chromium's explicit Show().
   * WM_WINDOWPOSCHANGING prevents that show from ever committing WS_VISIBLE.
   * CBT also covers Chromium's explicit SetForegroundWindow and SetFocus. */
  DWORD thread = GetCurrentThreadId();
  if (!activation_hook)
    activation_hook = SetWindowsHookExW(WH_CBT, window_activation, NULL, thread);
  if (activation_hook && !message_hook)
    message_hook = SetWindowsHookExW(WH_CALLWNDPROC, window_message, NULL, thread);
  guard->suppress = 1;
  guard->browser_id = browser_id;
  guard->receipt.native_visibility_observed = 1;
  if (!message_hook || !activation_hook || !track_window(guard, root)) {
    DWORD cause = GetLastError();
    if (!observed_windows) stop_hooks(browser_id);
    free(guard);
    SetLastError(cause);
    return NULL;
  }
  ++guard->refs;
  return guard;
}

int shim_extension_win_guard_allow_show(shim_extension_win_guard_t* guard, HWND hwnd) {
  if (!guard) return 0;
  int exact = hwnd && window_guard(GetAncestor(hwnd, GA_ROOT)) == guard;
  guard->suppress = 0;
  for (window_observer_t** at = &guard->windows; *at;) {
    window_observer_t* observer = *at;
    SetLastError(ERROR_SUCCESS);
    if (RemoveWindowSubclass(observer->hwnd, observe_window, 0)) {
      drop_observer(at, 0);
    } else {
      DWORD cause = GetLastError();
      goCefExtensionWindowGuardFailed(guard->browser_id, SHIM_EXTENSION_GUARD_DETACH,
                                      cause ? cause : ERROR_GEN_FAILURE);
      at = &observer->next;
    }
  }
  return exact;
}

void shim_extension_win_guard_read(shim_extension_win_guard_t* guard, shim_extension_visibility_t* out) {
  if (!guard || !out) return;
  *out = guard->receipt;
  if (guard->visible_windows) out->visible_ms += visible_interval_ms(guard->visible_since);
}
