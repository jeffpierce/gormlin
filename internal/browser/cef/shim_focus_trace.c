//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_focus_trace_private.h"
#include "shim_views_private.h"

#if defined(__linux__)
enum { NATIVE_INPUT_WINDOW_KEY = 1, NATIVE_INPUT_BROWSER_KEY_PRE = 2,
       NATIVE_INPUT_BROWSER_KEY_POST = 3, NATIVE_INPUT_VIEW_FOCUS = 4,
       NATIVE_INPUT_VIEW_BLUR = 5 };
extern void goCefNativeInputObserved(int handle, int context_kind, int phase);

void shim_native_input_observe(int handle, int phase) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL || slot->retiring) return;
  goCefNativeInputObserved(handle, slot->context_kind, phase);
}
#endif

/* Temporary, read-only focus ingress trace. All mutation happens on CEF's UI
 * thread through shim_focus_trace_arm/disarm; callbacks only enqueue bounded
 * metadata into Go and never inspect or consume key contents. */
enum { TRACE_VIEW_FOCUS = 1, TRACE_VIEW_BLUR = 2, TRACE_KEY_PRE = 3,
       TRACE_KEY_POST = 4, TRACE_WINDOW_FALLBACK = 5,
       TRACE_BROWSER_SET_FOCUS = 6, TRACE_BROWSER_GOT_FOCUS = 7,
       TRACE_SHELL_WM_LBUTTONDOWN = 8,
       TRACE_SHELL_NATIVE_MOUSE_ENTRY = 9,
       TRACE_CONTENT_NATIVE_MOUSE_ENTRY = 10 };
static int trace_active;
static int trace_count;
static int shell_view_focus = -1;
static int trace_id_length;
static unsigned short trace_id[65];
extern void goCefFocusTrace(int handle, int context_kind, int phase,
                            int logical_focus, int detail,
                            const unsigned short* id,
                            int id_length);
#if defined(_WIN32)
static ULONGLONG trace_expires;

static void CEF_CALLBACK view_gained_focus(cef_view_delegate_t* self,
                                            cef_view_t* view) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  (void)view;
  shim_focus_trace_view_state(delegate->handle, 1);
  if (view) view->base.release(&view->base);
}

static void CEF_CALLBACK view_lost_focus(cef_view_delegate_t* self,
                                          cef_view_t* view) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  (void)view;
  shim_focus_trace_view_state(delegate->handle, 0);
  if (view) view->base.release(&view->base);
}

void shim_focus_trace_install_view_delegate(cef_browser_view_delegate_t* delegate) {
  if (!delegate) return;
  shell_view_focus = -1;
  delegate->base.on_focus = view_gained_focus;
  delegate->base.on_blur = view_lost_focus;
}

int CEF_CALLBACK shim_focus_trace_window_key_fallback(
    cef_window_delegate_t* self, cef_window_t* window,
    const cef_key_event_t* event) {
  (void)self; (void)window; (void)event;
  if (g_shell_handle > 0) shim_focus_trace_key(g_shell_handle, TRACE_WINDOW_FALLBACK);
  if (window) window->base.base.base.release(&window->base.base.base);
  return 0;
}

#elif defined(__linux__)
static void CEF_CALLBACK linux_view_gained_focus(cef_view_delegate_t* self,
                                                   cef_view_t* view) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  (void)view;
  shim_focus_trace_view_state(delegate->handle, 1);
  shim_native_input_observe(delegate->handle, NATIVE_INPUT_VIEW_FOCUS);
  if (view) view->base.release(&view->base);
}

static void CEF_CALLBACK linux_view_lost_focus(cef_view_delegate_t* self,
                                                cef_view_t* view) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  (void)view;
  shim_focus_trace_view_state(delegate->handle, 0);
  shim_native_input_observe(delegate->handle, NATIVE_INPUT_VIEW_BLUR);
  if (view) view->base.release(&view->base);
}

void shim_focus_trace_install_view_delegate(cef_browser_view_delegate_t* delegate) {
  if (!delegate) return;
  shell_view_focus = -1;
  delegate->base.on_focus = linux_view_gained_focus;
  delegate->base.on_blur = linux_view_lost_focus;
}

int CEF_CALLBACK shim_focus_trace_window_key_fallback(
    cef_window_delegate_t* self, cef_window_t* window,
    const cef_key_event_t* event) {
  (void)self; (void)window; (void)event;
  if (g_shell_handle > 0)
    shim_native_input_observe(g_shell_handle, NATIVE_INPUT_WINDOW_KEY);
  if (window) window->base.base.base.release(&window->base.base.base);
  return 0;
}

#else
void shim_focus_trace_install_view_delegate(cef_browser_view_delegate_t* delegate) {
  (void)delegate;
}
int CEF_CALLBACK shim_focus_trace_window_key_fallback(
    cef_window_delegate_t* self, cef_window_t* window,
    const cef_key_event_t* event) {
  (void)self; (void)window; (void)event;
  if (window) window->base.base.base.release(&window->base.base.base);
  return 0;
}
#endif

static void trace_emit(int handle, int phase, int focus, int detail) {
  shim_slot_t* slot;
  if (!trace_active || trace_count >= 8) return;
#if defined(_WIN32)
  if (GetTickCount64() >= trace_expires) {
    shim_focus_trace_disarm();
    return;
  }
#endif
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring) return;
  trace_count++;
  goCefFocusTrace(handle, slot->context_kind, phase, focus, detail, trace_id,
                  trace_id_length);
  if (trace_count >= 8) trace_active = 0;
}

int shim_focus_trace_arm(int handle, const unsigned short* id, int length) {
#if defined(_WIN32)
  shim_slot_t* slot = shim_slot_get(handle);
  int i;
  if (!slot || slot->retiring || slot->context_kind != SHIM_CONTEXT_SHELL || !id ||
      length <= 0 || length > 64) return -2;
  for (i = 0; i < length; i++) {
    unsigned short c = id[i];
    if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
          (c >= '0' && c <= '9') || c == '_' || c == '-')) return -2;
    trace_id[i] = c;
  }
  trace_id[length] = 0;
  trace_id_length = length;
  trace_count = 0;
  trace_expires = GetTickCount64() + 10000;
  trace_active = 1;
  return shell_view_focus;
#else
  (void)handle; (void)id; (void)length;
  return -2;
#endif
}

void shim_focus_trace_disarm(void) {
  trace_active = 0;
  trace_count = 0;
  trace_id_length = 0;
}

void shim_focus_trace_view_state(int handle, int focused) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->context_kind != SHIM_CONTEXT_SHELL) return;
  shell_view_focus = focused ? 1 : 0;
  trace_emit(handle, focused ? TRACE_VIEW_FOCUS : TRACE_VIEW_BLUR,
             shell_view_focus, 0);
}

void shim_focus_trace_key(int handle, int phase) {
  trace_emit(handle, phase, shell_view_focus, 0);
}

void shim_focus_trace_browser(int handle, int phase, int detail) {
  trace_emit(handle, phase, shell_view_focus, detail);
}

void shim_focus_trace_shell_native_click(int handle) {
  trace_emit(handle, TRACE_SHELL_WM_LBUTTONDOWN, shell_view_focus, 0);
}

void shim_focus_trace_mouse_entry(int handle, int phase) {
  if (phase == TRACE_SHELL_NATIVE_MOUSE_ENTRY ||
      phase == TRACE_CONTENT_NATIVE_MOUSE_ENTRY)
    trace_emit(handle, phase, shell_view_focus, 0);
}

int shim_focus_trace_native_input_active(void) {
#if defined(_WIN32)
  if (trace_active && GetTickCount64() >= trace_expires)
    shim_focus_trace_disarm();
#endif
  return trace_active;
}

#if !defined(_WIN32)
int shim_focus_getmessage_status(unsigned long long* thread_id) {
  if (thread_id != NULL) *thread_id = 0;
  return 0;
}
#endif
