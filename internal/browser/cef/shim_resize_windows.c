//go:build windows

#include "shim_internal.h"

/* A native edge drag, caption drag, or window menu runs its own message loop
 * inside DispatchMessage. Keep servicing the existing CEF owner thread through
 * that loop. Never create a second pump thread or activate a content view. */
extern void goCefModalPump(int phase, unsigned int error,
    unsigned long long window, unsigned long long timer, int osmodal,
    int loop);

/* Loop kinds shared with nativepump_nested_windows.go. */
enum { MODAL_LOOP_NONE = 0, MODAL_LOOP_MOVE_SIZE = 1, MODAL_LOOP_MENU = 2 };

static HWND resize_window;
static UINT_PTR resize_timer;
static int resize_loop;
static void (*set_modal_loop)(int);

int shim_resize_read_bounds(unsigned long long window, int* bounds) {
  RECT rect;
  if (!bounds || !GetWindowRect((HWND)(ULONG_PTR)window, &rect)) return 0;
  bounds[0] = rect.left; bounds[1] = rect.top;
  bounds[2] = rect.right - rect.left; bounds[3] = rect.bottom - rect.top;
  return 1;
}

static void observe_resize(int phase, unsigned int error, HWND hwnd,
                           UINT_PTR timer) {
  goCefModalPump(phase, error, (unsigned long long)(ULONG_PTR)hwnd,
      (unsigned long long)timer, set_modal_loop != NULL, resize_loop);
}

static void end_resize(HWND hwnd) {
  if (resize_window != hwnd) return;
  UINT_PTR timer = resize_timer;
  if (resize_timer) KillTimer(hwnd, resize_timer);
  resize_timer = 0;
  resize_window = NULL;
  if (set_modal_loop) set_modal_loop(0);
  observe_resize(2, 0, hwnd, timer);
  resize_loop = MODAL_LOOP_NONE;
}

/* CEF documents cef_set_osmodal_loop for TrackPopupMenu-style modal loops. */
static void begin_resize(HWND hwnd, int loop) {
  if (set_modal_loop == NULL) {
    HMODULE module = GetModuleHandleW(L"libcef.dll");
    if (module) set_modal_loop = (void*)GetProcAddress(module, "cef_set_osmodal_loop");
  }
  resize_window = hwnd;
  resize_loop = loop;
  if (set_modal_loop) set_modal_loop(1);
  resize_timer = SetTimer(hwnd, (UINT_PTR)&resize_timer, 10, NULL);
  observe_resize(1, resize_timer ? 0 : GetLastError(), hwnd, resize_timer);
}

int shim_resize_message(HWND hwnd, UINT message, WPARAM wparam) {
  /* A move or size chosen from the window menu replaces that menu's loop. */
  if (message == WM_ENTERSIZEMOVE && resize_window == hwnd &&
      resize_loop == MODAL_LOOP_MENU)
    end_resize(hwnd);
  if (resize_window == NULL &&
      (message == WM_ENTERSIZEMOVE || message == WM_ENTERMENULOOP)) {
    begin_resize(hwnd, message == WM_ENTERSIZEMOVE ? MODAL_LOOP_MOVE_SIZE
                                                   : MODAL_LOOP_MENU);
  } else if (message == WM_TIMER && resize_window == hwnd &&
             resize_timer && wparam == resize_timer) {
    observe_resize(0, 0, hwnd, resize_timer);
    return 1;
  } else if ((message == WM_EXITSIZEMOVE && resize_loop == MODAL_LOOP_MOVE_SIZE) ||
             (message == WM_EXITMENULOOP && resize_loop == MODAL_LOOP_MENU) ||
             message == WM_NCDESTROY) {
    end_resize(hwnd);
  }
  return 0;
}
