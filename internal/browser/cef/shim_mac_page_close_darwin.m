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
  if (window) window->base.base.base.release(&window->base.base.base);
  return r; /* never shown by CEF; the stage rect is applied to the NSWindow */
}
static int CEF_CALLBACK win_frameless(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  if (window) window->base.base.base.release(&window->base.base.base);
  return 1;
}
static int CEF_CALLBACK win_no(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  if (window) window->base.base.base.release(&window->base.base.base);
  return 0; /* resize, maximize and minimize: the stage rect owns the frame */
}

static void CEF_CALLBACK win_created(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  pw->api.base.base.base.add_ref(&pw->api.base.base.base); /* delegate stack guard */
  window->base.base.base.add_ref(&window->base.base.base); /* callback stack guard */
  if (!pw->window && !pw->destroyed) {
    window->base.base.base.add_ref(&window->base.base.base);
    pw->window = window; /* retained before any reentrant close callback */
  }
  shim_mac_page_window_bind(pw, window);
  window->base.base.base.release(&window->base.base.base);
  window->base.base.base.release(&window->base.base.base); /* incoming CEF transfer */
  pw->api.base.base.base.release(&pw->api.base.base.base);
}

/* The close is accepted: hide the window (kept alive) and stop presenting. */
static void begin_closing(shim_mac_page_window_t* pw, const char* source) {
  shim_mac_content_t* r = shim_mac_content_get(pw->handle);
  if (pw->closing) return;
  pw->closing = 1;
  pw->pending = 0;
  if (!r || r->incarnation != pw->incarnation) return;
  r->closing = 1;
  r->visible = 0;
  r->owner_active = 0;
  shim_mac_cursor_remove(r);
  shim_mac_page_detach(r, "detach_close");
  shim_mac_page_receipt_record("close_begin", r, source);
}

/* try_close_browser answers 0 while the page prompt (Leave site?) waits for the
 * operator. The tab stays visible and usable: Stay changes nothing, Leave
 * closes the browser, which closes this window from on_browser_destroyed.
 * Nothing here forces a close. */
static int CEF_CALLBACK win_can_close(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  pw->api.base.base.base.add_ref(&pw->api.base.base.base); /* callback stack guard */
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
  if (ok) {
    begin_closing(pw, "close_accepted");
  } else {
    pw->pending = 1;
    shim_mac_page_receipt("close_pending_operator", pw->handle, 0, pw->window_id, 0, 0, 0, 0,
                          "page_prompt_open_awaiting_stay_or_leave");
  }
  if (window) window->base.base.base.release(&window->base.base.base);
  pw->api.base.base.base.release(&pw->api.base.base.base);
  return ok;
}

static void CEF_CALLBACK win_closing(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  (void)window;
  shim_mac_page_receipt("window_closing", pw->handle, 0, pw->window_id, 0, 0, 0, 0, "");
  if (window) window->base.base.base.release(&window->base.base.base);
}

static void CEF_CALLBACK win_destroyed(cef_window_delegate_t* self, cef_window_t* window) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)self;
  pw->api.base.base.base.add_ref(&pw->api.base.base.base); /* callback stack guard */
  (void)window;
  pw->destroyed = 1;
  /* This is the native Views-window destruction callback, unlike the earlier
   * browser BeforeClose and close request, so it is the window retire witness. */
  shim_lifecycle_window_retire(pw->window_token);
  pw->window_token = 0;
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
  if (window) window->base.base.base.release(&window->base.base.base);
  pw->api.base.base.base.release(&pw->api.base.base.base); /* registry owner */
  pw->api.base.base.base.release(&pw->api.base.base.base); /* callback stack guard */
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

static void close_native_window(shim_mac_page_window_t* pw) {
  cef_window_t* window = pw->window;
  if (!window) return;
  window->base.base.base.add_ref(&window->base.base.base);
  if (!window->is_closed(window)) window->close(window);
  window->base.base.base.release(&window->base.base.base);
}

/* The page browser is gone (Leave, or the page closed itself): finish the
 * window close in cefclient order. Called from the view delegate. */
void shim_mac_page_window_browser_gone(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  shim_mac_page_window_t* pw = r ? (shim_mac_page_window_t*)r->pw : NULL;
  if (!pw || pw->closing) return;
  shim_mac_page_receipt_record("browser_gone", r, pw->pending ? "operator_chose_leave" : "page_closed");
  close_native_window(pw);
}

void shim_mac_page_window_request_close(int handle, const char* source) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  shim_mac_page_window_t* pw = r ? (shim_mac_page_window_t*)r->pw : NULL;
  if (!r) return;
  if (!pw || !pw->window) {
    /* No Views window exists (creation never completed): close the browser. */
    cef_browser_t* browser = shim_table_get(handle);
    cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
    shim_mac_page_receipt_record("close_without_window", r, source);
    if (host) { host->close_browser(host, 1); host->base.release(&host->base); }
    return;
  }
  if (pw->closing) return;
  if (pw->pending)
    shim_mac_page_receipt_record("close_declined", r,
        "earlier_close_not_completed_operator_chose_stay_or_prompt_still_open");
  shim_mac_page_receipt_record("close_requested", r, source);
  close_native_window(pw);
}

void shim_mac_content_before_close(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r) return;
  shim_mac_page_receipt_record("content_closed", r, "before_close");
  shim_mac_content_forget(handle);
}


/* Handles of windows not yet destroyed (for the bounded shutdown wait). */
int shim_mac_page_live_handles(int* out, int cap) {
  int n = 0;
  for (int i = 0; i < PAGE_REGISTRY_MAX && n < cap; ++i)
    if (g_pages[i]) out[n++] = g_pages[i]->handle;
  return n;
}
