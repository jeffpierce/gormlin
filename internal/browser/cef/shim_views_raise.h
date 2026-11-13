#ifndef GORMLIN_SHIM_VIEWS_RAISE_H
#define GORMLIN_SHIM_VIEWS_RAISE_H

/* Bringing the running window forward (a second launch, a notification click,
 * a link opened from another app) never changes its size state: a minimized
 * window comes back to the size it had, maximized included; a maximized or
 * full-screen window stays that way; a normal one is only raised and
 * activated. Windows: shim_views_raise.c and Linux: shim_views_raise.c;
 * macOS: shim_views_raise_darwin.m. CEF UI thread only. */
enum {
  SHIM_RAISE_LIVE = 1,               /* the application window exists */
  SHIM_RAISE_WAS_ACTIVE = 2,         /* it was already the active window */
  SHIM_RAISE_WAS_MINIMIZED = 4,      /* it was minimized and was restored */
  SHIM_RAISE_WAS_HIDDEN = 8,         /* it (or the app, on macOS) was hidden and was shown */
  SHIM_RAISE_FOREGROUND_REFUSED = 16 /* Windows refused the foreground switch */
};

/* Returns the bits above; 0 when there is no live window. */
int shim_views_window_raise(void);
/* 1 when the window is the active one, 0 when not, -1 when there is none. */
int shim_views_window_active(void);

#endif
