//go:build windows

#include "shim_internal.h"
#include "shim_secure_capture.h"
#include <commctrl.h>
#include <dwmapi.h>
#include <wchar.h>

static HHOOK create_hook;
static const wchar_t profile_property[] = L"Gormlin.SecureTransientProfile";
static const wchar_t withheld_property[] = L"Gormlin.SecureTransientWithheld";

static void receipt(const char* cause, const char* effect, uint64_t profile, DWORD error) {
  shim_secure_surface_receipt("chromium_transient", (char*)cause, (char*)effect, profile, 0, (int)error);
}

static LRESULT CALLBACK guard_window(HWND hwnd, UINT message, WPARAM wp, LPARAM lp,
                                     UINT_PTR id, DWORD_PTR profile);

/* The page a window belongs to: the first owner or parent that is a guarded
 * transient or a window the lifecycle knows. */
static int window_owner(HWND hwnd, uint64_t* profile) {
  *profile = 0;
  while (hwnd) {
    *profile = (uintptr_t)GetPropW(hwnd, profile_property);
    if (*profile) return SHIM_NATIVE_OWNER_PAGE;
    int owner = shim_lifecycle_native_window_owner((uintptr_t)hwnd, profile);
    if (owner != SHIM_NATIVE_OWNER_NONE) return owner;
    hwnd = (GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_CHILD)
        ? GetParent(hwnd) : GetWindow(hwnd, GW_OWNER);
  }
  return SHIM_NATIVE_OWNER_NONE;
}

static int visible_under(uintptr_t handle, uintptr_t root) {
  HWND hwnd = (HWND)handle;
  return IsWindowVisible(hwnd) && (!root || GetAncestor(hwnd, GA_ROOT) == (HWND)root);
}

static uint64_t pending_profile(void) {
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next)
    if (e->profile && !e->created && !e->retired && !shim_life_atomic_load(&e->envelope_released))
      return e->profile;
  return 0;
}

static HWND window_under_pointer(void) {
  DWORD at = GetMessagePos();
  POINT point = {(short)LOWORD(at), (short)HIWORD(at)};
  HWND hwnd = WindowFromPoint(point);
  return hwnd && GetWindowThreadProcessId(hwnd, NULL) == GetCurrentThreadId() ? hwnd : NULL;
}

/* The Secure profile a new top-level window belongs to, 0 for an ordinary
 * one; *cause says how it was decided. A native owner settles it. Chromium
 * creates its menu, list and tooltip hosts with no owner: those belong to the
 * page being used, the focused one or the one under the pointer. A window that
 * still can't be placed is Secure only while Secure content is on screen. */
static uint64_t transient_profile(HWND parent, const char** cause) {
  uint64_t profile, focused, pointed;
  int owner = window_owner(parent, &profile);
  *cause = "native_owner";
  if (owner == SHIM_NATIVE_OWNER_PAGE) return profile;
  if (owner == SHIM_NATIVE_OWNER_SHELL) {
    /* The shell is one capture unit with the page it shows. */
    *cause = "shell_owner";
    return shim_lifecycle_window_profile_where(visible_under, (uintptr_t)GetAncestor(parent, GA_ROOT));
  }
  *cause = "secure_creation_pending";
  if ((profile = pending_profile())) return profile;
  HWND focus = GetFocus();
  if (!focus) focus = GetActiveWindow();
  HWND pointer = window_under_pointer();
  int focus_owner = window_owner(focus, &focused), pointer_owner = window_owner(pointer, &pointed);
  /* A page hidden by a tab switch can keep the native focus; it is not the
   * page in use. One hidden by a sign-out still may not show anything. */
  if (focused && !IsWindowVisible(focus) && shim_profile_show_allowed(focused)) {
    focused = 0;
    focus_owner = SHIM_NATIVE_OWNER_NONE;
  }
  *cause = "focused_page";
  if (focused) return focused;
  *cause = "page_under_pointer";
  if (pointed) return pointed;
  *cause = "ordinary_page_in_use";
  if (focus_owner == SHIM_NATIVE_OWNER_PAGE || pointer_owner == SHIM_NATIVE_OWNER_PAGE) return 0;
  *cause = "shell_in_use";
  HWND shell = focus_owner == SHIM_NATIVE_OWNER_SHELL ? focus
      : pointer_owner == SHIM_NATIVE_OWNER_SHELL ? pointer : NULL;
  if (!shell) *cause = "owner_unknown";
  return shim_lifecycle_window_profile_where(visible_under, (uintptr_t)(shell ? GetAncestor(shell, GA_ROOT) : NULL));
}

/* One line each time the reason windows are left ordinary changes, only while
 * Secure content is on screen. */
static void note_ordinary(const char* cause) {
  static const char* last;
  uint64_t profile = shim_lifecycle_window_profile_where(visible_under, 0);
  if (!profile) last = NULL;
  else if (cause != last) receipt(last = cause, "left_ordinary", profile, 0);
}
static int apply_exclusion(HWND hwnd, uint64_t profile) {
  if (!shim_profile_show_allowed(profile)) {
    receipt("secure_signed_out", "show_refused", profile, 0);
    return 0;
  }
  DWORD affinity, error;
  if (!shim_secure_capture_apply(hwnd, &affinity, &error) || affinity != SHIM_WDA_EXCLUDEFROMCAPTURE) {
    receipt("capture_unprotected", "show_refused", profile, error);
    return 0;
  }
  if (!shim_profile_show_allowed(profile)) {
    receipt("secure_signed_out", "show_refused", profile, 0);
    return 0;
  }
  return 1;
}

static int cloak(HWND hwnd, uint64_t profile) {
  BOOL on = TRUE;
  HRESULT hr = DwmSetWindowAttribute(hwnd, DWMWA_CLOAK, &on, sizeof(on));
  if (FAILED(hr)) {
    receipt("native_cloak_failed", "show_refused", profile, (DWORD)hr);
    return 0;
  }
  return 1;
}

int shim_secure_transient_withhold(HWND hwnd, uint64_t profile) {
  uint64_t guarded_profile = (uintptr_t)GetPropW(hwnd, profile_property);
  if (!guarded_profile) return 0;
  if (!profile) profile = guarded_profile;
  if (!SetPropW(hwnd, withheld_property, (HANDLE)1))
    receipt("native_withhold_marker_failed", "show_refused", profile, GetLastError());
  return cloak(hwnd, profile);
}

static LRESULT CALLBACK guard_window(HWND hwnd, UINT message, WPARAM wp, LPARAM lp,
                                     UINT_PTR id, DWORD_PTR profile) {
  if (message == WM_CREATE) {
    /* Protect before calling Chromium's creation handler, even for callers
     * that show with SWP_NOSENDCHANGING. A failed HWND stays cloaked. */
    if (apply_exclusion(hwnd, profile))
      receipt("capture_exclusion_confirmed", "show_allowed", profile, 0);
    else if (!shim_secure_transient_withhold(hwnd, profile))
      return -1;
  } else if (message == WM_WINDOWPOSCHANGING && lp &&
             (((WINDOWPOS*)lp)->flags & SWP_SHOWWINDOW)) {
    if (GetPropW(hwnd, withheld_property) || !apply_exclusion(hwnd, profile)) {
      shim_secure_transient_withhold(hwnd, profile);
      LRESULT result = DefSubclassProc(hwnd, message, wp, lp);
      WINDOWPOS* position = (WINDOWPOS*)lp;
      position->flags &= ~SWP_SHOWWINDOW;
      position->flags |= SWP_HIDEWINDOW | SWP_NOACTIVATE;
      return result;
    }
  } else if (message == WM_NCDESTROY) {
    RemoveWindowSubclass(hwnd, guard_window, id);
    RemovePropW(hwnd, withheld_property);
    RemovePropW(hwnd, profile_property);
  }
  return DefSubclassProc(hwnd, message, wp, lp);
}

static int has_explicit_gate(const wchar_t* name) {
  return !IS_INTRESOURCE(name) &&
      (!wcscmp(name, L"GormlinPopupFrame") || !wcscmp(name, L"GormlinSecureDevTools"));
}

static LRESULT CALLBACK create_window(int code, WPARAM wp, LPARAM lp) {
  if (code == HCBT_CREATEWND) {
    CREATESTRUCTW* create = ((CBT_CREATEWNDW*)lp)->lpcs;
    if (!(create->style & WS_CHILD) && create->hwndParent != HWND_MESSAGE &&
        !has_explicit_gate(create->lpszClass)) {
      const char* cause;
      uint64_t profile = transient_profile(create->hwndParent, &cause);
      HWND hwnd = (HWND)wp;
      if (!profile) note_ordinary(cause);
      else {
        receipt(cause, "secure_owner_assigned", profile, 0);
        if (!SetPropW(hwnd, profile_property, (HANDLE)(uintptr_t)profile)) {
          receipt("native_profile_marker_failed", "creation_refused", profile, GetLastError());
          return 1;
        }
        if (!SetWindowSubclass(hwnd, guard_window, 0, (DWORD_PTR)profile)) {
          DWORD error = GetLastError();
          RemovePropW(hwnd, profile_property);
          receipt("native_subclass_failed", "creation_refused", profile, error);
          return 1;
        }
      }
    }
  }
  return CallNextHookEx(NULL, code, wp, lp);
}

int shim_secure_transients_start(void) {
  if (create_hook) return 1;
  create_hook = SetWindowsHookExW(WH_CBT, create_window, NULL, GetCurrentThreadId());
  if (!create_hook) receipt("native_hook_failed", "profile_refused", 0, GetLastError());
  return create_hook != NULL;
}

void shim_secure_transients_stop(void) {
  if (!create_hook) return;
  if (UnhookWindowsHookEx(create_hook)) create_hook = NULL;
  else receipt("native_unhook_failed", "hook_retained", 0, GetLastError());
}

struct hide_result {
  uint64_t profile;
  unsigned int confirmed, unconfirmed;
};

static BOOL CALLBACK hide_transient(HWND hwnd, LPARAM data) {
  struct hide_result* result = (struct hide_result*)data;
  uint64_t profile = (uintptr_t)GetPropW(hwnd, profile_property);
  if (profile == result->profile) {
    /* Keep the HWND off screen even if Chromium later attempts to re-show it
     * without sending WM_WINDOWPOSCHANGING. */
    int cloaked = shim_secure_transient_withhold(hwnd, profile);
    int hidden = shim_window_native_hide((uintptr_t)hwnd);
    if (cloaked || hidden) {
      result->confirmed++;
      receipt("secure_signed_out", "window_hidden", profile, 0);
    } else {
      result->unconfirmed++;
      receipt("secure_signed_out", "hide_unconfirmed", profile, GetLastError());
    }
  }
  return TRUE;
}

void shim_secure_transients_hide(uint64_t generation, unsigned int* confirmed, unsigned int* unconfirmed) {
  struct hide_result result = {.profile = generation};
  if (!EnumThreadWindows(GetCurrentThreadId(), hide_transient, (LPARAM)&result)) {
    result.unconfirmed++;
    receipt("native_enumeration_failed", "hide_unconfirmed", generation, GetLastError());
  }
  *confirmed += result.confirmed;
  *unconfirmed += result.unconfirmed;
}
