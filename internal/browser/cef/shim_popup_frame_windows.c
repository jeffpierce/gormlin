//go:build windows

#include "shim_internal.h"
#include "shim_secure.h"

/* A page popup's plain window: the popup is a Chrome child of this frame (as tabs
 * are of the shell), sized from window.open features, instead of Chrome's UI window. */

extern void goCefPopupWindowPlaced(int opener_handle, int popup_id, int x, int y,
    int outer_w, int outer_h, int client_w, int client_h, int dpi, int features);
extern void goCefPopupWindowAdopted(int opener_handle, int browser_id, int matched_by);
extern void goCefPopupWindowClose(int opener_handle, int browser_id, int outcome);

#define FRAME_PENDING_MAX 16
#define FRAME_DEFAULT_W 900
#define FRAME_DEFAULT_H 700
#define FRAME_FIT_TIMER 1
#define FRAME_FIT_TRIES 100
#define WM_POPUP_FRAME_DESTROY (WM_APP + 0x47)

typedef struct {
  HWND frame;
  int opener_id, opener_handle, popup_id;
  unsigned long long seq; /* creation order, for the oldest-pending match */
} pending_frame_t;

static pending_frame_t g_frames[FRAME_PENDING_MAX];
static const wchar_t k_frame_class[] = L"GormlinPopupFrame";

/* The opener's oldest pending frame (its creation order), 0 when it has none. */
unsigned long long shim_popup_frame_oldest(int opener_id) {
  unsigned long long oldest = 0;
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].frame != NULL && g_frames[i].opener_id == opener_id &&
        (oldest == 0 || g_frames[i].seq < oldest))
      oldest = g_frames[i].seq;
  return oldest;
}

static UINT window_dpi(HWND hwnd) {
  typedef UINT (WINAPI *get_dpi_t)(HWND);
  get_dpi_t get_dpi = (get_dpi_t)(void*)GetProcAddress(GetModuleHandleW(L"user32.dll"), "GetDpiForWindow");
  UINT dpi = get_dpi != NULL && hwnd != NULL ? get_dpi(hwnd) : 96;
  return dpi != 0 ? dpi : 96;
}

static void outer_for_client(RECT* r, DWORD style, UINT dpi) {
  typedef BOOL (WINAPI *adjust_t)(LPRECT, DWORD, BOOL, DWORD, UINT);
  adjust_t adjust = (adjust_t)(void*)GetProcAddress(GetModuleHandleW(L"user32.dll"), "AdjustWindowRectExForDpi");
  if (adjust != NULL) adjust(r, style, FALSE, 0, dpi);
  else AdjustWindowRectEx(r, style, FALSE, 0);
}

/* The popup browser's widget is the frame's only child; it fills the client. */
static int fit_child(HWND frame) {
  RECT client;
  HWND child = GetWindow(frame, GW_CHILD);
  if (child == NULL || !GetClientRect(frame, &client)) return 0;
  SetWindowPos(child, NULL, 0, 0, client.right, client.bottom, SWP_NOZORDER | SWP_NOACTIVATE);
  return 1;
}

static void forget_pending(HWND frame) {
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].frame == frame) memset(&g_frames[i], 0, sizeof(g_frames[i]));
}

int shim_resize_message(HWND hwnd, UINT message, WPARAM wparam);

static LRESULT CALLBACK frame_proc(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
  /* Dragging or sizing this native frame runs Windows' modal loop; keep CEF serviced. */
  if (shim_resize_message(hwnd, message, wparam)) return 0;
  switch (message) {
    case WM_SIZE:
      fit_child(hwnd);
      return 0;
    case WM_TIMER:
      if (wparam == FRAME_FIT_TIMER) {
        LONG_PTR tries = GetWindowLongPtrW(hwnd, GWLP_USERDATA) + 1;
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, tries);
        if (fit_child(hwnd) || tries >= FRAME_FIT_TRIES) KillTimer(hwnd, FRAME_FIT_TIMER);
        return 0;
      }
      break;
    case WM_SETFOCUS: {
      HWND child = GetWindow(hwnd, GW_CHILD);
      if (child != NULL) SetFocus(child);
      return 0;
    }
    case WM_CLOSE:
      /* No child: CEF is already tearing the popup down; its BeforeClose releases us. */
      if (!shim_popup_frame_close_requested(hwnd, GetWindow(hwnd, GW_CHILD) != NULL))
        DestroyWindow(hwnd);
      return 0;
    case WM_POPUP_FRAME_DESTROY:
      DestroyWindow(hwnd);
      return 0;
    case WM_NCDESTROY:
      forget_pending(hwnd);
      break;
  }
  return DefWindowProcW(hwnd, message, wparam, lparam);
}

static int register_frame_class(HINSTANCE instance) {
  WNDCLASSEXW wc;
  memset(&wc, 0, sizeof(wc));
  wc.cbSize = sizeof(wc);
  wc.lpfnWndProc = frame_proc;
  wc.hInstance = instance;
  wc.hCursor = LoadCursorW(NULL, (LPCWSTR)IDC_ARROW);
  wc.hbrBackground = (HBRUSH)(COLOR_WINDOW + 1);
  wc.lpszClassName = k_frame_class;
  return RegisterClassExW(&wc) != 0 || GetLastError() == ERROR_CLASS_ALREADY_EXISTS;
}

int shim_popup_frame_prepare(int opener_handle, int opener_id, int popup_id,
    const cef_popup_features_t* f, cef_window_info_t* window_info, unsigned int* win32_error) {
  HINSTANCE instance = GetModuleHandleW(NULL);
  HWND owner = (HWND)(ULONG_PTR)shim_views_window_handle();
  const DWORD style = WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN;
  UINT dpi = window_dpi(owner);
  RECT outer, anchor, client;
  MONITORINFO mi;
  pending_frame_t* slot = NULL;
  int has_w = f != NULL && f->widthSet && f->width > 0, has_h = f != NULL && f->heightSet && f->height > 0;
  int has_x = f != NULL && f->xSet, has_y = f != NULL && f->ySet;
  int x, y, w, h;
  *win32_error = 0;
  for (int i = 0; i < FRAME_PENDING_MAX && slot == NULL; i++)
    if (g_frames[i].frame == NULL) slot = &g_frames[i];
  if (slot == NULL) {
    *win32_error = ERROR_NO_MORE_ITEMS;
    return 0;
  }
  /* window.open's width and height are the content size, in DIPs. */
  outer.left = outer.top = 0;
  outer.right = MulDiv(has_w ? f->width : FRAME_DEFAULT_W, (int)dpi, 96);
  outer.bottom = MulDiv(has_h ? f->height : FRAME_DEFAULT_H, (int)dpi, 96);
  outer_for_client(&outer, style, dpi);
  w = outer.right - outer.left;
  h = outer.bottom - outer.top;
  if (owner == NULL || !GetWindowRect(owner, &anchor)) SystemParametersInfoW(SPI_GETWORKAREA, 0, &anchor, 0);
  x = has_x ? MulDiv(f->x, (int)dpi, 96) : anchor.left + (anchor.right - anchor.left - w) / 2;
  y = has_y ? MulDiv(f->y, (int)dpi, 96) : anchor.top + (anchor.bottom - anchor.top - h) / 2;
  RECT want = {x, y, x + w, y + h};
  mi.cbSize = sizeof(mi);
  if (GetMonitorInfoW(MonitorFromRect(&want, MONITOR_DEFAULTTONEAREST), &mi)) {
    RECT wa = mi.rcWork;
    if (w > wa.right - wa.left) w = wa.right - wa.left;
    if (h > wa.bottom - wa.top) h = wa.bottom - wa.top;
    if (x + w > wa.right) x = wa.right - w;
    if (y + h > wa.bottom) y = wa.bottom - h;
    if (x < wa.left) x = wa.left;
    if (y < wa.top) y = wa.top;
  }
  if (!register_frame_class(instance)) {
    *win32_error = GetLastError();
    return 0;
  }
  HWND frame = CreateWindowExW(0, k_frame_class, L"", style, x, y, w, h, owner, NULL, instance, NULL);
  if (frame == NULL) {
    *win32_error = GetLastError();
    return 0;
  }
  shim_slot_t* owner_slot = shim_slot_get(opener_handle);
  if (owner_slot != NULL && owner_slot->context_kind == SHIM_CONTEXT_SECURE) {
    /* A secure tab's popup frame is its own top-level window: never captured. */
    BOOL applied = SetWindowDisplayAffinity(frame, 0x11 /* WDA_EXCLUDEFROMCAPTURE */);
    goCefSecurePopupCapture(opener_handle, popup_id, applied ? 1 : 0, applied ? 0 : GetLastError());
  }
  GetClientRect(frame, &client);
  slot->frame = frame;
  slot->opener_id = opener_id;
  slot->opener_handle = opener_handle;
  slot->popup_id = popup_id;
  slot->seq = shim_popup_seq_next();
  window_info->parent_window = frame;
  window_info->style = WS_CHILD | WS_VISIBLE | WS_CLIPCHILDREN | WS_CLIPSIBLINGS | WS_TABSTOP;
  window_info->ex_style = 0;
  window_info->bounds.x = 0;
  window_info->bounds.y = 0;
  window_info->bounds.width = client.right;
  window_info->bounds.height = client.bottom;
  window_info->runtime_style = CEF_RUNTIME_STYLE_CHROME; /* must match the opener */
  goCefPopupWindowPlaced(opener_handle, popup_id, x, y, w, h, client.right, client.bottom,
                         (int)dpi, (has_w && has_h ? 1 : 0) | (has_x && has_y ? 2 : 0));
  return 1;
}

/* Finds the frame this new popup was created in (its root window, else the
 * opener's oldest pending frame), shows it, and returns it. NULL: none. */
void* shim_popup_frame_adopt(cef_browser_t* browser, int opener_handle, int opener_id,
                             int* popup_id) {
  cef_browser_host_t* host = browser->get_host(browser);
  HWND hwnd = NULL, root = NULL;
  int match = -1, matched_by = 0, browser_id = browser->get_identifier(browser);
  *popup_id = -1;
  if (host != NULL) {
    hwnd = (HWND)host->get_window_handle(host);
    host->base.release(&host->base);
  }
  if (hwnd != NULL) root = GetAncestor(hwnd, GA_ROOT);
  for (int i = 0; i < FRAME_PENDING_MAX && match < 0; i++)
    if (root != NULL && g_frames[i].frame == root) { match = i; matched_by = 1; }
  /* No widget yet: the opener's oldest pending frame is this popup's. */
  for (int i = 0; i < FRAME_PENDING_MAX && root == NULL && matched_by != 1; i++)
    if (g_frames[i].frame != NULL && g_frames[i].opener_id == opener_id &&
        (match < 0 || g_frames[i].seq < g_frames[match].seq)) { match = i; matched_by = 2; }
  goCefPopupWindowAdopted(opener_handle, browser_id, matched_by);
  if (match < 0) return NULL;
  HWND frame = g_frames[match].frame;
  *popup_id = g_frames[match].popup_id;
  memset(&g_frames[match], 0, sizeof(g_frames[match]));
  if (!fit_child(frame)) SetTimer(frame, FRAME_FIT_TIMER, 30, NULL);
  ShowWindow(frame, SW_SHOWNORMAL);
  SetForegroundWindow(frame);
  return frame;
}

void shim_popup_frame_title(void* frame, const cef_string_t* title) {
  wchar_t text[256];
  size_t n = title != NULL ? title->length : 0;
  if (frame == NULL) return;
  if (n > 255) n = 255;
  if (n > 0) memcpy(text, title->str, n * sizeof(wchar_t));
  text[n] = 0;
  SetWindowTextW((HWND)frame, text);
}

/* Destroyed after the current CEF callback returns, never inside it. */
void shim_popup_frame_release(void* frame) {
  if (frame != NULL) PostMessageW((HWND)frame, WM_POPUP_FRAME_DESTROY, 0, 0);
}

/* Drops pending frames: one aborted popup, or (popup_id < 0) every pending
 * frame of an opener browser or of a tab handle. */
void shim_popup_frame_abort(int opener_id, int popup_id, int opener_handle) {
  for (int i = 0; i < FRAME_PENDING_MAX; i++) {
    pending_frame_t* p = &g_frames[i];
    int hit = p->frame != NULL &&
              ((opener_handle != 0 && p->opener_handle == opener_handle) ||
               (p->opener_id == opener_id && (popup_id < 0 || p->popup_id == popup_id)));
    if (!hit) continue;
    goCefPopupWindowClose(p->opener_handle, -1, 4);
    shim_popup_frame_release(p->frame);
    memset(p, 0, sizeof(*p));
  }
}
