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
void shim_popup_close_all(void);

/* shim_popup_request.c: an allowed popup's target origin and path until it opens. */
#define SHIM_POPUP_URL_CAP 2048
int shim_popup_request_note(int opener_id, int opener_handle, int popup_id,
                            const cef_string_t* url);
int shim_popup_request_take(int opener_id, int popup_id, unsigned short* out);
void shim_popup_request_drop(int opener_id, int popup_id, int opener_handle);

/* Popup frames (shim_popup_frame_windows.c); other platforms keep CEF's default.
 * prepare returns 0, cause in *win32_error, when the popup must be refused.
 * adopt sets *popup_id to the matched frame's request (-1 when none). */
#if defined(_WIN32)
int shim_popup_frame_prepare(int opener_handle, int opener_id, int popup_id,
    const cef_popup_features_t* features, cef_window_info_t* window_info,
    unsigned int* win32_error);
void* shim_popup_frame_adopt(cef_browser_t* browser, int opener_handle, int opener_id,
    int* popup_id);
void shim_popup_frame_title(void* frame, const cef_string_t* title);
void shim_popup_frame_release(void* frame);
void shim_popup_frame_abort(int opener_id, int popup_id, int opener_handle);
int shim_popup_frame_close_requested(void* frame, int may_request);
#else
static inline int shim_popup_frame_prepare(int opener_handle, int opener_id, int popup_id,
    const cef_popup_features_t* features, cef_window_info_t* window_info,
    unsigned int* win32_error) {
  (void)opener_handle; (void)opener_id; (void)popup_id; (void)features;
  (void)window_info; (void)win32_error;
  return 1;
}
static inline void* shim_popup_frame_adopt(cef_browser_t* b, int h, int o, int* popup_id) {
  (void)b; (void)h; (void)o;
  *popup_id = -1;
  return NULL;
}
static inline void shim_popup_frame_title(void* f, const cef_string_t* t) { (void)f; (void)t; }
static inline void shim_popup_frame_release(void* f) { (void)f; }
static inline void shim_popup_frame_abort(int o, int p, int h) { (void)o; (void)p; (void)h; }
#endif

/* shim_page_permission.c: deferred web-page permission requests. */
int shim_page_permission_request(cef_browser_t* browser, int handle,
    int popup, int media, uint64_t prompt_id, const cef_string_t* origin,
    uint32_t requested, void* callback);
void shim_page_permission_withdraw_prompt(cef_browser_t* browser,
    uint64_t prompt_id, int result);
void shim_page_permission_browser_closed(int browser_id);

#endif
