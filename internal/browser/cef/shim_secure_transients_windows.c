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

/* Chromium can create an Aura menu host without a Win32 owner. Prefer an
 * exact native owner, then treat ambiguous creation on the single CEF UI
 * thread as Secure while a Secure browser is pending or live. */
static uint64_t transient_profile(HWND parent) {
  while (parent) {
    uint64_t profile = (uintptr_t)GetPropW(parent, profile_property);
    if (profile) return profile;
    uint64_t owner = shim_lifecycle_native_window_profile((uintptr_t)parent);
    if (owner) return owner;
    parent = (GetWindowLongPtrW(parent, GWL_STYLE) & WS_CHILD)
        ? GetParent(parent) : GetWindow(parent, GW_OWNER);
  }
  uint64_t profile = 0;
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next)
    if (!e->retired && e->profile > profile) profile = e->profile;
  return profile;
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
      uint64_t profile = transient_profile(create->hwndParent);
      HWND hwnd = (HWND)wp;
      if (profile) {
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
