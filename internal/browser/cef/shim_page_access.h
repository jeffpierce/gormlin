#ifndef CEF_SHIM_PAGE_ACCESS_H
#define CEF_SHIM_PAGE_ACCESS_H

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
  SHIM_EV_POPUP_REFUSED = 43,   /* str = target URL, aux = tracked popup count at the cap */
  SHIM_EV_POPUP_ABORTED = 44,   /* aux = popup_id */
  SHIM_EV_POPUP_ADDRESS = 45,   /* str = popup URL */
  SHIM_EV_POPUP_TITLE = 46      /* str = popup title */
};

/* Answers one deferred page permission request. decision: 1 accept, 2 deny,
 * 3 dismiss. mode is what Chromium keeps afterwards: 1 default, 2 allow
 * (an Always-allow rule), 3 Allow once. Returns 1 when answered, 0 when the
 * request is unknown or already gone, -1 for a bad mode. CEF UI thread only. */
int shim_page_permission_respond(unsigned long long request_id, int decision, int mode);

/* Answers one held page JavaScript dialog (shim_jsdialog.c). accept 1 is OK;
 * text is the prompt input (UTF-16). Returns 1 when answered, 0 when the dialog
 * is unknown or already gone. CEF UI thread only. */
int shim_jsdialog_respond(unsigned long long dialog_id, int accept, const unsigned short* text, int text_len);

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

/* Whether a popup committed a document of its own (shim_popup_history.c),
 * read when its main frame asks for another application's link. */
#define SHIM_POPUP_HISTORY_NONE 0       /* not a popup: not read */
#define SHIM_POPUP_HISTORY_BLANK 1      /* only about:blank, or nothing */
#define SHIM_POPUP_HISTORY_OWN 2        /* an address other than about:blank */
#define SHIM_POPUP_HISTORY_UNREADABLE 3 /* not read; kept as if its own */

#endif
