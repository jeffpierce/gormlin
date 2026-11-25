#ifndef CEF_SHIM_PAGE_ACCESS_INTERNAL_H
#define CEF_SHIM_PAGE_ACCESS_INTERNAL_H

/* Included at the end of shim_internal.h. */

/* shim_popup.c: page popups tracked against their opener. */
void shim_popup_install(cef_life_span_handler_t* lifespan);
int shim_popup_after_created(cef_browser_t* browser);
/* Cancels the browser's open permission requests and closes its popups. */
void shim_page_access_browser_closing(cef_browser_t* browser);
void shim_popup_address(cef_browser_t* browser, const cef_string_t* url);
void shim_popup_title(cef_browser_t* browser, const cef_string_t* title);
int shim_popup_tracked(int browser_id);
int shim_popup_opener_handle(int browser_id);
/* The page kind a tab popup of this opener tab runs in: its opener's profile. */
int shim_popup_opener_kind(int opener_handle);
void shim_popup_close_all(void);
/* shim_app_link.c: 1 when a popup's target is another application's link; it
 * is offered on the opener's tab and the popup is not created. */
int shim_app_link_popup_kept(cef_browser_t* opener, int opener_handle,
                             const cef_string_t* target_url, int user_gesture);
/* shim_popup_history.c: SHIM_POPUP_HISTORY_* (shim_page_access.h). */
int shim_popup_history(cef_browser_t* browser);

/* shim_popup_request.c: an allowed popup's target origin and path until it opens. */
#define SHIM_POPUP_URL_CAP 2048
int shim_popup_request_note(int opener_id, int opener_handle, int popup_id,
                            const cef_string_t* url);
int shim_popup_request_take(int opener_id, int popup_id, unsigned short* out);
void shim_popup_request_drop(int opener_id, int popup_id, int opener_handle);

/* Preserve CEF's disposition and request attribution until exact adoption. */
#define SHIM_POPUP_DISPOSITION_MASK 0xff
#define SHIM_POPUP_USER_GESTURE 0x100
#define SHIM_POPUP_EXTENSION 0x200
#define SHIM_POPUP_REFUSED 9
int shim_popup_route(cef_frame_t* frame, int disposition, int user_gesture);
void goCefPopupTabFailed(int handle, int opener_handle, int popup_id, int routing,
    int cause, char* detail);

/* Page popups adopted as Gormlin tabs (shim_popup_tab_windows.c on
 * Windows, shim_popup_tab_darwin.m on the Mac), and the page canvas
 * (shim_page_canvas_windows.c). Linux keeps CEF's default. */
#if defined(_WIN32) || defined(__APPLE__)
#define SHIM_POPUP_TABS 1
int shim_popup_tab_prepare(int opener_handle, int opener_id, int popup_id, int routing,
    cef_window_info_t* window_info, cef_dictionary_value_t** extra_info);
int shim_popup_tab_reserved(int opener_id,int popup_id);
int shim_popup_tab_adopt(cef_browser_t* browser, int opener_id);
void shim_popup_tab_abort(int opener_id, int popup_id, const char* cause);
#else
#define SHIM_POPUP_TABS 0
static inline int shim_popup_tab_prepare(int h, int o, int p, int d, cef_window_info_t* w,
    cef_dictionary_value_t** e) {
  (void)h; (void)o; (void)p; (void)d; (void)w; (void)e;
  return 0;
}
static inline int shim_popup_tab_adopt(cef_browser_t* b, int o) { (void)b; (void)o; return 0; }
static inline void shim_popup_tab_abort(int o, int p, const char* cause) { (void)o; (void)p; (void)cause; }
#endif
#if defined(_WIN32) || defined(__APPLE__)
void shim_page_canvas_apply(cef_browser_t* browser, int phase);
#else
static inline void shim_page_canvas_apply(cef_browser_t* b, int phase) { (void)b; (void)phase; }
#endif

/* shim_page_permission.c: deferred web-page permission requests. */
int shim_page_permission_request(cef_browser_t* browser, int handle,
    int popup, int media, uint64_t prompt_id, const cef_string_t* origin,
    uint32_t requested, void* callback);
void shim_page_permission_withdraw_prompt(cef_browser_t* browser,
    uint64_t prompt_id, int result);
void shim_page_permission_browser_closed(int browser_id);
/* shim_jsdialog.c: page JavaScript dialogs held for the shell. */
void shim_jsdialog_browser_closed(int browser_id);
/* A tab page's beforeunload prompt (Leave this page?) was raised, or the person
 * declined it (Stay). A quit waiting on the pages lets that page be shown while
 * it asks, and a Stay cancels the quit. Per system: shim_page_close_windows.c,
 * shim_linux_lifecycle.c, shim_view_ops_darwin.c. */
void shim_page_close_prompt_raised(int handle);
void shim_page_close_declined(int handle);
/* A main-frame navigation ends the browser's Allow-once grants. */
void shim_page_permission_navigation(int browser_id);

#include "shim_page_permission_target.h"

/* shim_page_permission_sweep.c: libcef string-list exports for preference keys. */
typedef size_t (*fp_string_list_size_t)(cef_string_list_t);
typedef int (*fp_string_list_value_t)(cef_string_list_t, size_t, cef_string_t*);
extern fp_string_list_size_t p_cef_string_list_size;
extern fp_string_list_value_t p_cef_string_list_value;

#endif
