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

/* shim_page_permission.c: deferred web-page permission requests. */
int shim_page_permission_request(cef_browser_t* browser, int handle,
    int popup, int media, uint64_t prompt_id, const cef_string_t* origin,
    uint32_t requested, void* callback);
void shim_page_permission_withdraw_prompt(cef_browser_t* browser,
    uint64_t prompt_id, int result);
void shim_page_permission_browser_closed(int browser_id);

#endif
