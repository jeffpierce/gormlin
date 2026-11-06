#ifndef GORMLIN_SHIM_MAC_PAGE_WINDOW_H
#define GORMLIN_SHIM_MAC_PAGE_WINDOW_H

#include "shim_presentation_mac.h"
#include "shim_views_private.h"

/* One page = one Chrome-style CEF Views window with one Chrome BrowserView.
 * The delegate is the state: api must stay first. It is freed by CEF after
 * on_window_destroyed, so a record must never rely on it past that point; the
 * registry below is what deferred work checks. */
typedef struct shim_mac_page_window_t {
  cef_window_delegate_t api;
  int handle, closing, destroyed, pending;
  uint64_t incarnation;
  long window_id;
  int init_w, init_h;
  cef_window_t* window;     /* owned ref, released in on_window_destroyed */
  cef_browser_view_t* view; /* owned ref, released in on_window_destroyed */
  void* ns_window;          /* borrowed NSWindow */
} shim_mac_page_window_t;

/* Registry (shim_mac_page_close_darwin.m). */
int shim_mac_page_registry_add(shim_mac_page_window_t* pw);
void shim_mac_page_registry_remove(shim_mac_page_window_t* pw);
int shim_mac_page_registry_has(const shim_mac_page_window_t* pw);
void shim_mac_page_registry_each(void (*fn)(shim_mac_page_window_t*, void*), void* arg);
void shim_mac_page_window_install(shim_mac_page_window_t* pw); /* delegate callbacks */

/* Window build (shim_mac_page_create_darwin.m): builds the Views window around
 * view, which must already carry the caller's reference. Returns NULL with
 * *cause naming the failure. */
shim_mac_page_window_t* shim_mac_page_window_build(int handle, cef_browser_view_t* view,
                                                   int w, int h, const char** cause);

/* Native side (shim_mac_page_window_darwin.m). */
void shim_mac_page_window_bind(shim_mac_page_window_t* pw, cef_window_t* window);
void shim_mac_page_detach(shim_mac_content_t* record, const char* why);
void shim_mac_page_receipt(const char* action, int handle, int browser_id,
                           long window_id, int x, int y, int w, int h,
                           const char* detail);
void shim_mac_page_receipt_record(const char* action, shim_mac_content_t* r,
                                  const char* detail);

/* Shell stage (shim_mac_stage_host_darwin.m): the selected
 * normal page's BrowserView is a child view of the Chrome-style shell window,
 * inside one transparent panel whose box-layout insets are the stage rect, so
 * its NSView lives in the shell NSWindow. At most one page is on stage. A
 * secure page, or any refused step, keeps the own-window path above. */
int shim_mac_stage_show(shim_mac_content_t* r); /* 1 on stage, 0 own window, -1 not yet */
void shim_mac_stage_release(shim_mac_content_t* r, const char* why);
int shim_mac_stage_holds(const shim_mac_content_t* r);
int shim_mac_stage_sync(shim_mac_content_t* r); /* stage rect -> panel insets */
void shim_mac_stage_focus(int handle);
int shim_mac_stage_owns_responder(void);
int shim_mac_stage_hit(void* ns_event);
void shim_mac_stage_shell_destroyed(void);
/* Visible NSWindow list receipt (shim_mac_window_census_darwin.m). */
void shim_mac_window_census(const char* after, int handle);
void shim_mac_window_census_settled(const char* after, int handle);


#endif
