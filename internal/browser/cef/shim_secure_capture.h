#ifndef CEF_SHIM_SECURE_CAPTURE_H
#define CEF_SHIM_SECURE_CAPTURE_H

/* Before a secure surface is shown, its window's capture exclusion is applied
 * and read back, and Go decides (secure_capture.go,
 * internal/browser/securecapture). On Windows it is shown only when Windows
 * reads the exclusion back as on; otherwise it stays hidden, Go writes the
 * receipt with the native cause and shows the operator why. On macOS Go shows
 * it either way and logs the request as requested, not proven. Linux is not
 * gated (X11 has no per-window exclusion).
 *
 * Surfaces, numbered as securecapture.Surface. */
enum {
  SHIM_SECURE_CAPTURE_TOP_LEVEL = 1,    /* Windows: the whole Gormlin window */
  SHIM_SECURE_CAPTURE_PAGE_WINDOW = 2,  /* macOS: a secure page's own window */
  SHIM_SECURE_CAPTURE_POPUP_WINDOW = 3, /* a popup window a secure tab opened */
  SHIM_SECURE_CAPTURE_DEVTOOLS_WINDOW = 4 /* a secure page's DevTools window */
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
#define SHIM_WDA_EXCLUDEFROMCAPTURE 0x11
int shim_secure_capture_apply(HWND window, DWORD* affinity, DWORD* error);
int shim_secure_transients_start(void);
void shim_secure_transients_stop(void);
/* Permanently withholds an unexpected guarded popup HWND before closing it. */
int shim_secure_transient_withhold(HWND window, uint64_t profile);
/* Hidden parent established before a Secure profile can start. */
HWND shim_secure_hidden_parent(void);
/* Excludes window from capture, reads it back and asks Go. 1: show. */
int shim_secure_capture_hwnd_gate(HWND window, int handle, int browser_id, int surface);
/* The top-level window before handle's secure content is shown. 1: show. */
int shim_secure_capture_top_level_gate(int handle);
/* 1 while any secure tab's content is visible (the top-level window must then
 * stay excluded). */
int shim_secure_capture_any_visible(void);
/* Restore, raise and activation re-run the gate, since what Windows did to the
 * window may have dropped the exclusion: visible Secure content that fails is
 * hidden, and Secure content Go asked to show that the gate held back is shown
 * once it passes. Returns how many were hidden. UI thread. */
int shim_secure_capture_recheck(void);
/* 1 when message is about to bring hwnd back on screen (restore, maximize,
 * show, leaving minimized). The shell and popup frames gate on it first. */
int shim_secure_capture_showing_message(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam);
/* A secure popup frame's message: gate before it comes back on screen. On a
 * no, its page is hidden and 1 is returned; the frame's owner then retires the
 * popup (shim_popup_capture_lost), or refuses it if this was its first show. */
int shim_secure_capture_popup_frame_message(HWND frame, int opener_handle, int browser_id,
                                            UINT message, WPARAM wparam, LPARAM lparam);
/* Retires a shown secure popup whose window lost capture protection, without
 * beforeunload, superseding an ordinary close that is waiting on Leave/Stay:
 * its page is already hidden (shim_popup.c). 1: close issued. */
int shim_popup_capture_lost(int browser_id);
/* shim_show without the gate, for the gate's own callers. */
void shim_show_native(int handle, int show);
#endif

#if defined(__APPLE__)
/* Asks for NSWindowSharingNone on ns_window (an NSWindow*), reads the sharing
 * type back and asks Go. Main thread. 1: show. */
int shim_mac_secure_capture_gate(void* ns_window, int handle, int browser_id, int surface);
#endif

#endif
