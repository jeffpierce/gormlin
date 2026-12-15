//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_ext_uninstall.h"
#include <wchar.h>

static int dark_profile(cef_browser_host_t* host) {
  cef_request_context_t* context = host->get_request_context(host);
  if (!context) return 0;
  int dark = shim_profile_is_dark(context);
  context->base.base.release(&context->base.base);
  return dark;
}

static int anchor(cef_browser_host_t* host, unsigned long long owner, shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  HWND child = host->get_window_handle(host);
  HWND main = (HWND)(uintptr_t)owner;
  RECT main_bounds, previous;
  if (!IsWindowVisible(main) || IsIconic(main))
    return SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE;
  if (!child || child == main || GetAncestor(child, GA_ROOT) != main ||
      !GetWindowRect(main, &main_bounds) || !GetWindowRect(child, &previous))
    return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  HWND parent = GetParent(child);
  POINT old = {previous.left, previous.top};
  POINT center = {main_bounds.left + (main_bounds.right - main_bounds.left) / 2,
                  main_bounds.top + (main_bounds.bottom - main_bounds.top) / 2};
  center.x -= (previous.right - previous.left) / 2;
  center.y -= (previous.bottom - previous.top) / 2;
  if (!parent || !ScreenToClient(parent, &center) || !ScreenToClient(parent, &old))
    return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  /* Position Chrome's 1px dialog host at the center of its native root.
   * Chrome constructs the window-modal widget from that host; Win32 uses
   * the top-level ancestor as the owner of a popup parented to a child. */
  if (!SetWindowPos(child, HWND_BOTTOM, center.x, center.y, 0, 0,
                    SWP_NOSIZE | SWP_NOACTIVATE)) return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  state->child = (unsigned long long)(uintptr_t)child;
  state->x = old.x;
  state->y = old.y;
  return 0;
#else
  /* ExtensionUninstall refuses before native dispatch on Linux and macOS. */
  (void)host; (void)owner; (void)state;
  return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
#endif
}

#if defined(_WIN32)
typedef struct {
  HWND main;
  shim_ext_uninstall_t* state;
  DWORD thread;
  HWND found;
  unsigned int count;
} popup_snapshot_t;

static BOOL CALLBACK snapshot_popup(HWND popup, LPARAM data) {
  popup_snapshot_t* snapshot = (popup_snapshot_t*)data;
  if (popup == snapshot->main || !IsWindowVisible(popup) || !GetWindow(popup, GW_OWNER) ||
      GetAncestor(popup, GA_ROOTOWNER) != snapshot->main) return TRUE;
  if (snapshot->state->popup_count >= 128) {
    snapshot->state->popup_snapshot_overflow = 1;
    return FALSE;
  }
  snapshot->state->popups[snapshot->state->popup_count++] = (unsigned long long)(uintptr_t)popup;
  return TRUE;
}

void shim_ext_uninstall_snapshot_popups(unsigned long long owner, shim_ext_uninstall_t* state) {
  state->popup_count = 0;
  state->popup_snapshot_overflow = 0;
  state->dialog = 0;
  state->dialog_thread = 0;
  state->dialog_candidates = 0;
  state->dialog_settled = 0;
  popup_snapshot_t snapshot = {(HWND)(uintptr_t)owner, state, 0, NULL, 0};
  EnumWindows(snapshot_popup, (LPARAM)&snapshot);
}

static int popup_preexisted(HWND popup, shim_ext_uninstall_t* state) {
  for (unsigned int i = 0; i < state->popup_count; ++i)
    if ((HWND)(uintptr_t)state->popups[i] == popup) return 1;
  return 0;
}

static int dialog_class(HWND popup) {
  wchar_t class_name[128] = {0};
  GetClassNameW(popup, class_name, (int)(sizeof(class_name) / sizeof(class_name[0])));
  return wcscmp(class_name, L"#32770") == 0 || wcscmp(class_name, L"Chrome_WidgetWin_1") == 0;
}

/* Count every candidate instead of taking the first: a confirmation is only
 * identified when exactly one new dialog-class popup appeared on the thread
 * that owns the control browser's window. */
static BOOL CALLBACK find_new_popup(HWND popup, LPARAM data) {
  popup_snapshot_t* snapshot = (popup_snapshot_t*)data;
  if (popup == snapshot->main || !IsWindowVisible(popup) || !GetWindow(popup, GW_OWNER) ||
      GetAncestor(popup, GA_ROOTOWNER) != snapshot->main ||
      popup_preexisted(popup, snapshot->state) ||
      GetWindowThreadProcessId(popup, NULL) != snapshot->thread || !dialog_class(popup)) return TRUE;
  snapshot->found = popup;
  snapshot->count++;
  return TRUE;
}

/* The recorded confirmation while it is still that window; never a search. */
static HWND recorded_dialog(HWND main, shim_ext_uninstall_t* state) {
  HWND dialog = (HWND)(uintptr_t)state->dialog;
  if (!dialog || !IsWindow(dialog) || GetWindowThreadProcessId(dialog, NULL) != state->dialog_thread ||
      GetAncestor(dialog, GA_ROOTOWNER) != main || !dialog_class(dialog)) return NULL;
  return dialog;
}
#endif

int shim_ext_uninstall_dialog_shown(unsigned long long owner, shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  HWND main = (HWND)(uintptr_t)owner;
  if (state->dialog) {
    HWND dialog = recorded_dialog(main, state);
    return dialog && IsWindowVisible(dialog);
  }
  if (state->dialog_settled || state->popup_snapshot_overflow || !IsWindow(main)) return 0;
  HWND child = (HWND)(uintptr_t)state->child;
  popup_snapshot_t snapshot = {main, state, 0, NULL, 0};
  if (child && IsWindow(child)) snapshot.thread = GetWindowThreadProcessId(child, NULL);
  if (!snapshot.thread) return 0;
  EnumWindows(find_new_popup, (LPARAM)&snapshot);
  state->dialog_candidates = snapshot.count;
  if (snapshot.count == 0) return 0;
  state->dialog_settled = 1;
  if (snapshot.count > 1) return -1;
  state->dialog = (unsigned long long)(uintptr_t)snapshot.found;
  state->dialog_thread = snapshot.thread;
  return 1;
#else
  (void)owner; (void)state;
  return 0;
#endif
}

int shim_ext_uninstall_close_dialog(unsigned long long owner, shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  /* Only the confirmation recorded by dialog_shown. Without one (never seen,
   * renderer-drawn or ambiguous) nothing is messaged; the caller retires the
   * control browser instead. */
  HWND dialog = recorded_dialog((HWND)(uintptr_t)owner, state);
  if (!dialog) return 0;
  DWORD_PTR result = 0;
  if (SendMessageTimeoutW(dialog, WM_CLOSE, 0, 0,
      SMTO_ABORTIFHUNG | SMTO_BLOCK, 2000, &result) == 0) return -1;
  return !IsWindow(dialog) || !IsWindowVisible(dialog) ? 1 : -1;
#else
  (void)owner; (void)state;
  return 0;
#endif
}

int shim_ext_uninstall_park(shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  HWND child = (HWND)(uintptr_t)state->child;
  return child && IsWindow(child) && SetWindowPos(child, NULL, state->x, state->y, 0, 0,
      SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOZORDER);
#else
  (void)state;
  return 0;
#endif
}

int shim_ext_uninstall_owner_visible(unsigned long long owner) {
#if defined(_WIN32)
  HWND main = (HWND)(uintptr_t)owner;
  return IsWindow(main) && IsWindowVisible(main) && !IsIconic(main);
#else
  (void)owner;
  return 0;
#endif
}

void shim_ext_uninstall_end(int handle, shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  cef_browser_t* browser = shim_table_get(handle);
  if (state->child && browser && browser->get_identifier(browser) == state->browser_id) {
    HWND child = (HWND)(uintptr_t)state->child;
    state->restore_failed = !SetWindowPos(child, NULL, state->x, state->y, 0, 0,
                                         SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOZORDER);
  }
#else
  (void)handle;
#endif
  state->child = 0;
}

const char* shim_ext_uninstall_begin(int handle, unsigned long long owner,
    shim_ext_uninstall_t* state) {
  cef_browser_t* browser = shim_ext_is_control(handle) ? shim_table_get(handle) : NULL;
  if (!browser) return "The Chrome extension page is gone; try the operation again";
  cef_frame_t* frame = browser->get_main_frame(browser);
  if (!frame) return "The Chrome extension page has no main frame";
  int is_extensions = shim_frame_url_has_prefix(frame, EXT_URL_PREFIX "/");
  frame->base.release(&frame->base);
  if (!is_extensions) return "The Chrome extension page navigated away; try the operation again";
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return "The Chrome extension page is gone; try the operation again";
  const char* error = NULL;
  state->browser_id = browser->get_identifier(browser);
  if ((state->anchor_failure = anchor(host, owner, state)) != 0) {
    error = "Chrome's uninstall confirmation cannot be attached to Gormlin's main window";
    if (state->anchor_failure == SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE)
      error = "Show or restore Gormlin's main window before removing an extension.";
  } else {
    state->dark = dark_profile(host);
  }
  host->base.release(&host->base);
  if (error) shim_ext_uninstall_end(handle, state);
  return error;
}
