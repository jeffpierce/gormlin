#ifndef CEF_SHIM_SECURE_CAPTURE_H
#define CEF_SHIM_SECURE_CAPTURE_H

/* A secure surface is shown only after its window was excluded from screen
 * capture and the OS read the exclusion back as on, and Go said yes
 * (secure_capture.go, internal/browser/securecapture). Otherwise the surface
 * stays hidden; Go writes the receipt with the native cause and shows the
 * operator why. Linux is not gated (X11 has no per-window exclusion).
 *
 * Surfaces, numbered as securecapture.Surface. */
enum {
  SHIM_SECURE_CAPTURE_TOP_LEVEL = 1,    /* Windows: the whole Gormlin window */
  SHIM_SECURE_CAPTURE_PAGE_WINDOW = 2,  /* macOS: a secure page's own window */
  SHIM_SECURE_CAPTURE_POPUP_WINDOW = 3  /* a popup window a secure tab opened */
};

/* UI thread. window: a native window was found; applied: the set call
 * succeeded; readback: the display affinity (Windows) or NSWindowSharingType
 * (macOS) the OS reports afterwards. 1: show the surface. */
extern int goCefSecureCaptureDecide(int handle, int browser_id, int surface, int window,
                                    int applied, unsigned int readback,
                                    unsigned int native_error);

/* 1 when handle is a secure tab: its slot or its lifecycle entry says so. */
int shim_secure_capture_handle(int handle);

#if defined(_WIN32)
#include <windows.h>
/* Excludes window from capture, reads it back and asks Go. 1: show. */
int shim_secure_capture_hwnd_gate(HWND window, int handle, int browser_id, int surface);
/* The top-level window before handle's secure content is shown. 1: show. */
int shim_secure_capture_top_level_gate(int handle);
/* 1 while any secure tab's content is visible (the top-level window must then
 * stay excluded). */
int shim_secure_capture_any_visible(void);
#endif

#if defined(__APPLE__)
/* Sets ns_window (an NSWindow*) to NSWindowSharingNone, reads the sharing
 * type back and asks Go. Main thread. 1: show. */
int shim_mac_secure_capture_gate(void* ns_window, int handle, int browser_id, int surface);
#endif

#endif
