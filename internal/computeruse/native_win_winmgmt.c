//go:build windows && cgo

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <string.h>
#include "native_win.h"

/* Window management: perform one show-state or geometry change and read the
 * window back. Go (FinishWindowAction) judges requested vs actual; this file
 * only refuses, with a typed cause, what the window itself cannot do. */

#define CU_WM_WAIT_MS 1500

static void wm_cause(char *out, size_t cap, const char *s) { if (cap) { strncpy(out, s, cap - 1); out[cap - 1] = 0; } }

typedef struct { int minimized, maximized, hasPos, x, y, hasSize, w, h; } WMTarget;

static int wm_reached(HWND h, const WMTarget *t) {
    if (t->minimized >= 0 && (IsIconic(h) != 0) != (t->minimized != 0)) return 0;
    if (t->maximized >= 0 && (IsZoomed(h) != 0) != (t->maximized != 0)) return 0;
    RECT r = {0};
    if (t->hasPos || t->hasSize) GetWindowRect(h, &r);
    if (t->hasPos && (r.left != t->x || r.top != t->y)) return 0;
    if (t->hasSize && (r.right - r.left != t->w || r.bottom - r.top != t->h)) return 0;
    return 1;
}

/* Waits for the target to be reached; a window that never gets there (it
 * refused, or clamped the size) simply times out and is read back as it is. */
static void wm_wait(HWND h, const WMTarget *t) {
    ULONGLONG deadline = GetTickCount64() + CU_WM_WAIT_MS;
    while (!wm_reached(h, t) && GetTickCount64() < deadline) Sleep(10);
}

int cu_window_manage(const char *id, const char *action, int x, int y, int width, int height, const RECT *expected, CUWindow *after, int *possible, char *cause, size_t cap) {
    *possible = 0;
    CUWindow current = {0};
    if (!cu_validate_window(id, &current)) { wm_cause(cause, cap, "window_stale_or_invalid"); return 0; }
    HWND h = (HWND)(uintptr_t)_strtoui64(id, NULL, 10);
    RECT now = {0};
    GetWindowRect(h, &now);
    if (!expected || now.left != expected->left || now.top != expected->top || now.right != expected->right || now.bottom != expected->bottom) {
        wm_cause(cause, cap, "window_geometry_changed"); return 0;
    }
    if (IsHungAppWindow(h)) { wm_cause(cause, cap, "window_not_responding"); return 0; }
    LONG_PTR style = GetWindowLongPtrW(h, GWL_STYLE);
    WMTarget t = { -1, -1, 0, 0, 0, 0, 0, 0 };
    if (!strcmp(action, "window_minimize")) {
        if (!(style & WS_MINIMIZEBOX)) { wm_cause(cause, cap, "window_not_minimizable"); return 0; }
        t.minimized = 1; *possible = 1;
        if (!IsIconic(h)) ShowWindowAsync(h, SW_SHOWMINNOACTIVE);
    } else if (!strcmp(action, "window_maximize")) {
        if (!(style & WS_MAXIMIZEBOX)) { wm_cause(cause, cap, "window_not_maximizable"); return 0; }
        t.minimized = 0; t.maximized = 1; *possible = 1;
        if (!IsZoomed(h) || IsIconic(h)) ShowWindowAsync(h, SW_MAXIMIZE);
    } else if (!strcmp(action, "window_restore")) {
        /* Leaves minimized first (Windows returns to the pre-minimize state,
         * which may be maximized), then leaves maximized. */
        t.minimized = 0; t.maximized = 0; *possible = 1;
        if (IsIconic(h)) {
            WMTarget up = { 0, -1, 0, 0, 0, 0, 0, 0 };
            ShowWindowAsync(h, SW_SHOWNOACTIVATE); wm_wait(h, &up);
        }
        if (IsZoomed(h)) ShowWindowAsync(h, SW_RESTORE);
    } else if (!strcmp(action, "window_move") || !strcmp(action, "window_resize")) {
        int move = !strcmp(action, "window_move");
        if (IsIconic(h)) { wm_cause(cause, cap, "window_minimized"); return 0; }
        if (IsZoomed(h)) { wm_cause(cause, cap, "window_maximized"); return 0; }
        if (!move && !(style & WS_THICKFRAME)) { wm_cause(cause, cap, "window_not_resizable"); return 0; }
        UINT flags = SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOOWNERZORDER | SWP_ASYNCWINDOWPOS | (move ? SWP_NOSIZE : SWP_NOMOVE);
        t.minimized = 0; t.maximized = 0;
        if (move) { t.hasPos = 1; t.x = x; t.y = y; } else { t.hasSize = 1; t.w = width; t.h = height; }
        *possible = 1;
        if (!SetWindowPos(h, NULL, move ? x : 0, move ? y : 0, move ? 0 : width, move ? 0 : height, flags)) {
            wm_cause(cause, cap, "window_position_call_failed"); return 0;
        }
    } else { wm_cause(cause, cap, "unsupported_window_action"); return 0; }
    wm_wait(h, &t);
    memset(after, 0, sizeof(*after));
    if (!cu_validate_window(id, after)) { wm_cause(cause, cap, "window_gone_after_action"); return 0; }
    return 1;
}
