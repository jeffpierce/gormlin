//go:build darwin

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>
#include "shim_mac_page_window.h"

/* Page window lifetime, cefclient views_window.cc order:
 *   window->close(); delegate can_close -> try_close_browser();
 *   on_before_close (slot retired, BEFORECLOSE to Go); on_window_closing;
 *   on_window_destroyed (view and window refs released here); then shutdown.
 * remove_child_view on a Chrome BrowserView crashes libcef: never called. */
#define PAGE_REGISTRY_MAX 256
#define FORCE_CLOSE_AFTER_MS 3000
static shim_mac_page_window_t* g_pages[PAGE_REGISTRY_MAX];

int shim_mac_page_registry_add(shim_mac_page_window_t* pw) {
  for (int i = 0; i < PAGE_REGISTRY_MAX; ++i)
    if (!g_pages[i]) { g_pages[i] = pw; return 1; }
  return 0;
}

int shim_mac_page_registry_has(const shim_mac_page_window_t* pw) {
  for (int i = 0; i < PAGE_REGISTRY_MAX; ++i)
    if (g_pages[i] == pw) return 1;
  return 0;
}

void shim_mac_page_registry_each(void (*fn)(shim_mac_page_window_t*, void*), void* arg) {
  for (int i = 0; i < PAGE_REGISTRY_MAX; ++i)
    if (g_pages[i]) fn(g_pages[i], arg);
}

int shim_mac_page_windows_live(void) {
  int n = 0;
  for (int i = 0; i < PAGE_REGISTRY_MAX; ++i) if (g_pages[i]) ++n;
  return n;
}

void shim_mac_page_registry_remove(shim_mac_page_window_t* pw) {
  for (int i = 0; i < PAGE_REGISTRY_MAX; ++i) if (g_pages[i] == pw) g_pages[i] = NULL;
}

static cef_runtime_style_t CEF_CALLBACK win_style(cef_window_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_CHROME;
}
static cef_rect_t CEF_CALLBACK win_bounds(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  cef_rect_t r = {0, 0, pw->init_w, pw->init_h};
  (void)window;
  return r; /* never shown by CEF; the stage rect is applied to the NSWindow */
}
static int CEF_CALLBACK win_frameless(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  return 1;
}
static int CEF_CALLBACK win_no(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  return 0; /* resize, maximize and minimize: the stage rect owns the frame */
}

static void CEF_CALLBACK win_created(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_bind((shim_mac_page_window_t*)self, window);
}

static int CEF_CALLBACK win_can_close(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  int ok = 1;
  (void)window;
  cef_browser_t* browser = pw->view ? pw->view->get_browser(pw->view) : NULL;
  if (browser) {
    cef_browser_host_t* host = browser->get_host(browser);
    if (host) {
      ok = host->try_close_browser(host);
      host->base.release(&host->base);
    }
    browser->base.release(&browser->base);
  }
  shim_mac_page_receipt("can_close", pw->handle, 0, pw->window_id, 0, 0, 0, 0,
                        ok ? "try_close_browser=1" : "try_close_browser=0_waiting_for_page");
  return ok;
}

static void CEF_CALLBACK win_closing(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  (void)window;
  shim_mac_page_receipt("window_closing", pw->handle, 0, pw->window_id, 0, 0, 0, 0, "");
}

static void CEF_CALLBACK win_destroyed(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  (void)window;
  pw->destroyed = 1;
  shim_mac_content_t* r = shim_mac_content_get(pw->handle);
  int record_alive = r && r->incarnation == pw->incarnation;
  if (record_alive) {
    /* on_before_close normally retired the record first; if not, never leave
     * the record pointing into a window that no longer exists. */
    shim_mac_page_detach(r, "detach_destroyed_before_close");
    r->window = r->container = r->page = NULL;
    r->pw = NULL;
  }
  shim_mac_page_receipt("window_destroyed", pw->handle, 0, pw->window_id, 0, 0, 0, 0,
                        record_alive ? "record_still_registered" : "record_already_retired");
  shim_mac_page_registry_remove(pw);
  pw->ns_window = NULL;
  cef_browser_view_t* view = pw->view;
  cef_window_t* owned = pw->window;
  pw->view = NULL;
  pw->window = NULL;
  if (view) view->base.base.release(&view->base.base);
  if (owned) owned->base.base.base.release(&owned->base.base.base);
}

void shim_mac_page_window_install(shim_mac_page_window_t* pw) {
  pw->api.get_window_runtime_style = win_style;
  pw->api.get_initial_bounds = win_bounds;
  pw->api.is_frameless = win_frameless;
  pw->api.can_resize = win_no;
  pw->api.can_maximize = win_no;
  pw->api.can_minimize = win_no;
  pw->api.on_window_created = win_created;
  pw->api.can_close = win_can_close;
  pw->api.on_window_closing = win_closing;
  pw->api.on_window_destroyed = win_destroyed;
}

/* Last resort for a page whose unload handler never lets try_close_browser
 * succeed, so quit cannot hang. Logged at WARN with the cause. */
static void arm_force_close(shim_mac_page_window_t* pw) {
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, FORCE_CLOSE_AFTER_MS * NSEC_PER_MSEC),
      dispatch_get_main_queue(), ^{
    if (!shim_mac_page_registry_has(pw) || pw->destroyed || !pw->view) return;
    cef_browser_t* browser = pw->view->get_browser(pw->view);
    cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
    shim_mac_page_receipt("force_close", pw->handle, 0, pw->window_id, 0, 0, 0, 0,
        "warn:window_still_open_after_close_request_forcing_browser_close");
    if (host) { host->close_browser(host, 1); host->base.release(&host->base); }
    if (browser) browser->base.release(&browser->base);
  });
}

void shim_mac_page_window_request_close(int handle, const char* source) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  shim_mac_page_window_t* pw = r ? (shim_mac_page_window_t*)r->pw : NULL;
  if (!r) return;
  if (!pw || !pw->window) {
    /* No Views window to close (creation never completed): close the browser. */
    cef_browser_t* browser = shim_table_get(handle);
    cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
    shim_mac_page_receipt_record("close_without_window", r, source);
    if (host) { host->close_browser(host, 1); host->base.release(&host->base); }
    return;
  }
  if (pw->closing) return;
  pw->closing = 1;
  r->closing = 1;
  r->visible = 0;
  r->owner_active = 0;
  shim_mac_cursor_remove(r);
  shim_mac_page_detach(r, "detach_close");
  shim_mac_page_receipt_record("close_begin", r, source);
  cef_window_t* window = pw->window;
  window->base.base.base.add_ref(&window->base.base.base);
  if (!window->is_closed(window)) window->close(window);
  window->base.base.base.release(&window->base.base.base);
  if (shim_mac_page_registry_has(pw) && !pw->destroyed) arm_force_close(pw);
}

void shim_mac_content_before_close(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r) return;
  shim_mac_page_receipt_record("content_closed", r, "before_close");
  shim_mac_content_forget(handle);
}

