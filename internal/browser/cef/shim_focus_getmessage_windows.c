//go:build windows

#include "shim_internal.h"
#include "shim_focus_trace_private.h"
#include "shim_views_private.h"
#include "shim_caption_windows.h"
#include "shim_page_activation.h"
#include "shim_presentation_trace.h"

/* Thread-local native shell-focus handoff. The hook inspects removed mouse
 * button-down message identity/target only; it never edits MSG or forwards
 * input. Content targets keep their existing BrowserHost ownership and are
 * reported once per button-down as SHIM_EV_PAGE_ACTIVATED, so the shell can
 * close its open panels on a click it never sees. */
static HHOOK focus_getmessage_hook;
static DWORD focus_getmessage_thread;

static int content_target(int handle, HWND target) {
  shim_slot_t* slot = shim_slot_get(handle);
  HWND content;
  if (!slot || slot->retiring || !shim_kind_is_page(slot->context_kind) || !slot->browser)
    return 0;
  content = (HWND)(ULONG_PTR)shim_get_hwnd(handle);
  return content != NULL && target != NULL &&
      (target == content || IsChild(content, target));
}

static int focus_button_message(UINT message) {
  return message == WM_LBUTTONDOWN || message == WM_RBUTTONDOWN ||
      message == WM_MBUTTONDOWN || message == WM_XBUTTONDOWN;
}

static LRESULT CALLBACK focus_getmessage_proc(int code, WPARAM wparam,
                                               LPARAM lparam) {
  if (code == HC_ACTION && wparam == PM_REMOVE && lparam != 0) {
    const MSG* message = (const MSG*)(ULONG_PTR)lparam;
    if (message->hwnd && (message->message == WM_LBUTTONDOWN || message->message == WM_RBUTTONDOWN)) {
      DWORD error = GetLastError();
      goCefPresentationClick((uintptr_t)message->hwnd, message->pt.x, message->pt.y, message->message);
      SetLastError(error);
    }
    shim_caption_nonclient_child(message);
    if (focus_button_message(message->message) && message->hwnd != NULL) {
      HWND shell = (HWND)(ULONG_PTR)shim_views_window_handle();
      int shell_target = shell != NULL &&
          (message->hwnd == shell || IsChild(shell, message->hwnd));
      int handle;
      for (handle = shim_table_next(0); handle;
           handle = shim_table_next(handle)) {
        if (content_target(handle, message->hwnd)) {
          if (shell_target || shim_focus_trace_native_input_active())
            shim_focus_trace_mouse_entry(handle, 10);
          shim_emit_event(handle, SHIM_EV_PAGE_ACTIVATED, NULL,
                          SHIM_PAGE_ACTIVATED_POINTER_DOWN);
          return CallNextHookEx(focus_getmessage_hook, code, wparam, lparam);
        }
      }
      if (shell_target && g_shell_handle > 0) {
        if (message->message == WM_LBUTTONDOWN)
          shim_caption_client_down(message->hwnd, message->lParam);
        shim_focus_trace_mouse_entry(g_shell_handle, 9);
        shim_slot_t* shell_slot = shim_slot_get(g_shell_handle);
        if (shell_slot && !shell_slot->retiring &&
            shell_slot->context_kind == SHIM_CONTEXT_SHELL && shell_slot->view &&
            shell_slot->browser && g_window != NULL &&
            !g_window->is_closed(g_window) &&
            GetForegroundWindow() == shell &&
            GetWindowThreadProcessId(shell, NULL) == GetCurrentThreadId())
          shim_focus(g_shell_handle);
      }
    }
  }
  return CallNextHookEx(focus_getmessage_hook, code, wparam, lparam);
}

void shim_focus_getmessage_install(void) {
  if (focus_getmessage_hook != NULL) return;
  focus_getmessage_thread = GetCurrentThreadId();
  focus_getmessage_hook = SetWindowsHookExW(WH_GETMESSAGE,
      focus_getmessage_proc, NULL, focus_getmessage_thread);
  if (focus_getmessage_hook == NULL) {
    shim_report_presentation_failure(g_shell_handle, "SetWindowsHookExW(WH_GETMESSAGE)", NULL);
    focus_getmessage_thread = 0;
  }
}

void shim_focus_getmessage_uninstall(void) {
  HHOOK hook = focus_getmessage_hook;
  if (hook == NULL) return;
  if (focus_getmessage_thread != GetCurrentThreadId()) return;
  if (!UnhookWindowsHookEx(hook))
    shim_report_presentation_failure(g_shell_handle, "UnhookWindowsHookEx(WH_GETMESSAGE)", NULL);
  focus_getmessage_hook = NULL;
  focus_getmessage_thread = 0;
}

int shim_focus_getmessage_status(unsigned long long* thread_id) {
  if (thread_id != NULL) *thread_id = focus_getmessage_thread;
  return focus_getmessage_hook != NULL;
}
