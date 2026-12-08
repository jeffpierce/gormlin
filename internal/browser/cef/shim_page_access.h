#ifndef CEF_SHIM_PAGE_ACCESS_H
#define CEF_SHIM_PAGE_ACCESS_H
#include <stdint.h>

/* Page popups and permission requests (shim_popup.c, shim_page_permission.c).
 * CEF-free: included by shim.h for Go. */

/* Popup event kinds for goCefEvent. handle = the opener's tab handle (0 when
 * the opener is not a Gormlin tab); aux = the popup's native browser id unless
 * stated. */
enum {
  /* str = target URL; aux = popup_id (20 bits) | gesture<<20 | no_javascript_access<<21 |
   * as_tab<<22 | disposition<<23. as_tab: the popup is created as a Gormlin tab. */
  SHIM_EV_POPUP_REQUESTED = 40,
  SHIM_EV_POPUP_OPENED = 41,    /* str = target origin+path; aux = browser id | url source<<24 */
  SHIM_EV_POPUP_CLOSED = 42,
  SHIM_EV_POPUP_REFUSED = 43,   /* str = target URL, aux = tracked popup count at the cap,
                                 * -(win32 error)-1 when its window failed, or
                                 * SHIM_POPUP_REFUSED_CAPTURE_WITHHELD */
  SHIM_EV_POPUP_ABORTED = 44,   /* aux = popup_id */
  SHIM_EV_POPUP_ADDRESS = 45,   /* str = popup URL */
  SHIM_EV_POPUP_TITLE = 46      /* str = popup title */
};
/* A Secure popup whose window could not be kept out of screen capture was
 * retired unshown. INT_MIN: no Win32 error is 0x7fffffff. */
#define SHIM_POPUP_REFUSED_CAPTURE_WITHHELD (-0x7fffffff - 1)
/* The frame error that becomes it on the refusal: -(0x7fffffff)-1. */
#define SHIM_POPUP_FRAME_CAPTURE_WITHHELD 0x7fffffffu


/* Answers one deferred page permission request. decision: 1 accept, 2 deny,
 * 3 dismiss. mode is what Chromium keeps afterwards: 1 default, 2 allow
 * (an Always-allow rule), 3 Allow once, 4 remembered Block. Returns 1 when answered, 0 when the
 * request is unknown or already gone, -1 for a bad mode, -2 if an Allow-once
 * grant cannot be retained (the native request is denied), -3 current rule
 * changed/pending or -4 shadow reservation refused (callback remains held),
 * -5 callback consumed but shadow/readback unconfirmed. CEF UI thread only. */
int shim_page_permission_respond(unsigned long long request_id, int decision, int mode);

/* Answers one held page JavaScript dialog (shim_jsdialog.c). accept 1 is OK;
 * text is the prompt input (UTF-16). Returns 1 when answered, 0 when the dialog
 * is unknown or already gone. CEF UI thread only. */
int shim_jsdialog_respond(unsigned long long dialog_id, int accept, const unsigned short* text, int text_len);
void shim_jsdialog_decline_attempt(uint64_t epoch,uint64_t attempt);
int shim_jsdialog_pending(unsigned long long id);

/* Linux X keyboard focus of a page tab (shim_linux_focus.c): -1 unavailable, else
 * bit 0 = the page view held focus, bit 1 = it still does after release. */
#if defined(__linux__)
int shim_linux_page_focus(int handle, int release);
int shim_linux_page_input(int handle, int enabled); /* 1 applied, 0 left alone, -1 unavailable */
#else
static inline int shim_linux_page_focus(int handle, int release) { (void)handle; (void)release; return -1; }
static inline int shim_linux_page_input(int handle, int enabled) { (void)handle; (void)enabled; return -1; }
#endif

/* Closes every popup whose opener tab is handle (the tab itself stays).
 * Returns the number of popup closes issued. CEF UI thread only. */
int shim_popup_close_for_opener(int handle);

/* Closes one popup window by its native browser id (an app link left it
 * blank). Returns 1 when a close was issued. CEF UI thread only. */
int shim_popup_close_one(int browser_id);
/* Exact live popup census/context projection, called only on CEF UI. */
int shim_popup_identity(int browser_id, uint64_t* epoch, uint64_t* key,
    uint64_t* profile, int* kind);

/* Whether a popup committed a document of its own (shim_popup_history.c),
 * read when its main frame asks for another application's link. */
#define SHIM_POPUP_HISTORY_NONE 0       /* not a popup: not read */
#define SHIM_POPUP_HISTORY_BLANK 1      /* only about:blank, or nothing */
#define SHIM_POPUP_HISTORY_OWN 2        /* an address other than about:blank */
#define SHIM_POPUP_HISTORY_UNREADABLE 3 /* not read; kept as if its own */

#endif
