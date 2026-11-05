//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_mac_page_window.h"
#include "include/capi/views/cef_fill_layout_capi.h"

/* Mac page creation: a Chrome-style BrowserView inside its own frameless CEF
 * Views window (never shown by CEF). The browser appears asynchronously, as
 * for the shell; Go waits on shim_views_ready like every Views browser. */
typedef struct {
  cef_browser_view_delegate_t api;
  int handle;
} page_view_delegate_t;

static cef_runtime_style_t CEF_CALLBACK view_style(cef_browser_view_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_CHROME;
}
static cef_chrome_toolbar_type_t CEF_CALLBACK view_toolbar(
    cef_browser_view_delegate_t* self, cef_browser_view_t* view) {
  (void)self; (void)view;
  return CEF_CTT_NONE; /* the shell draws all browser chrome */
}

static void CEF_CALLBACK view_browser_created(cef_browser_view_delegate_t* self,
    cef_browser_view_t* view, cef_browser_t* browser) {
  page_view_delegate_t* d = (page_view_delegate_t*)self;
  (void)view;
  /* A popup is reported on its opener delegate; adoption owns it. */
  if (!browser || browser->is_popup(browser)) return;
  shim_slot_t* slot = shim_slot_get(d->handle);
  if (!slot || slot->retiring || slot->browser) return;
  browser->base.add_ref(&browser->base);
  slot->browser = browser;
  slot->browser_id = browser->get_identifier(browser);
  shim_mac_content_t* r = slot->mac_content;
  if (r) r->browser_id = slot->browser_id;
  shim_mac_page_receipt("browser_created", d->handle, slot->browser_id,
                        r ? r->window_id : 0, 0, 0, 0, 0, "");
  shim_emit_event(d->handle, SHIM_EV_CREATED, NULL, slot->browser_id);
}

/* The page browser is gone (page-initiated close, or our own close): the
 * window goes with it, once. */
static void CEF_CALLBACK view_browser_destroyed(cef_browser_view_delegate_t* self,
    cef_browser_view_t* view, cef_browser_t* browser) {
  (void)self; (void)view;
  if (!browser) return;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  shim_mac_content_t* r = handle ? shim_mac_content_get(handle) : NULL;
  if (r) shim_mac_page_window_browser_gone(handle);
}

static int CEF_CALLBACK view_popup_created(cef_browser_view_delegate_t* self,
    cef_browser_view_t* view, cef_browser_view_t* popup_view, int is_devtools) {
  (void)self; (void)view;
  if (is_devtools || !popup_view) return 0;
  cef_browser_t* popup = popup_view->get_browser(popup_view);
  int handle = popup ? shim_table_find_by_browser_id(popup->get_identifier(popup)) : 0;
  if (popup) popup->base.release(&popup->base);
  if (!handle) return 0; /* not a Gormlin tab: CEF default popup window */
  return shim_mac_page_window_for_popup(handle, popup_view);
}

shim_mac_page_window_t* shim_mac_page_window_build(int handle, cef_browser_view_t* view,
                                                   int w, int h, const char** cause) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  const char* none = "none";
  if (!cause) cause = &none;
  if (!r) { *cause = "page_window_record_missing"; return NULL; }
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)shim_nav_rc_new(
      sizeof(cef_window_delegate_t), sizeof(shim_mac_page_window_t));
  if (!pw) { *cause = "page_window_delegate_allocation_failed"; return NULL; }
  pw->handle = handle;
  pw->incarnation = r->incarnation;
  pw->init_w = w;
  pw->init_h = h;
  pw->view = view;
  shim_mac_page_window_install(pw);
  if (!shim_mac_page_registry_add(pw)) { *cause = "page_window_registry_full"; return NULL; }
  r->pw = pw;
  cef_window_t* window = p_cef_window_create_top_level(&pw->api);
  if (!window) {
    shim_mac_page_registry_remove(pw);
    r->pw = NULL;
    pw->view = NULL;
    *cause = "page_window_create_failed";
    return NULL;
  }
  pw->window = window;
  cef_fill_layout_t* layout = window->base.set_to_fill_layout(&window->base);
  if (layout) layout->base.base.release(&layout->base.base);
  view->base.base.add_ref(&view->base.base); /* add_child_view consumes one */
  window->base.add_child_view(&window->base, &view->base);
  shim_mac_page_window_bind(pw, window); /* no-op when on_window_created ran */
  return pw;
}

int shim_mac_page_window_for_popup(int handle, cef_browser_view_t* popup_view) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  const char* cause = "none";
  if (!r || r->pw) {
    shim_mac_page_receipt("popup_window_refused", handle, 0, 0, 0, 0, 0, 0,
                          r ? "popup_record_already_has_window" : "popup_record_missing");
    return 0;
  }
  popup_view->base.base.add_ref(&popup_view->base.base); /* the window ref */
  int w = r->width > 0 ? r->width : 800, h = r->height > 0 ? r->height : 600;
  shim_mac_page_window_t* pw = shim_mac_page_window_build(handle, popup_view, w, h, &cause);
  if (!pw) {
    popup_view->base.base.release(&popup_view->base.base);
    shim_mac_page_receipt("popup_window_failed", handle, r->browser_id, 0, r->x, r->y, w, h, cause);
    return 0;
  }
  shim_mac_page_receipt_record("popup_window_created", r, "tab_popup_view_adopted");
  shim_mac_content_refresh(r);
  return 1;
}

int shim_mac_content_create(int x, int y, int w, int h,
    const unsigned short* url, int len, int kind) {
  shim_creation_begin();
  if (![NSThread isMainThread])
    return shim_creation_fail("mac_content_create_requires_main_thread");
  if (!g_window) return shim_creation_fail("shell_window_unavailable");
  if (!p_cef_browser_view_create || !p_cef_window_create_top_level)
    return shim_creation_fail("cef_views_api_unavailable");
  cef_request_context_t* context =
      shim_kind_is_page(kind) ? shim_context_for_kind(kind) : NULL;
  NSView* shell = (NSView*)g_window->get_window_handle(g_window);
  if (!context) return shim_creation_fail("browser_context_unavailable");
  if (!shell || ![shell window])
    return shim_creation_fail("shell_native_view_unavailable");
  /* Construction precedes the first stamped shell measurement. Use real
   * native bounds while hidden; only StageRect may authorize display. */
  if (w <= 0) w = (int)NSWidth([shell bounds]);
  if (h <= 0) h = (int)NSHeight([shell bounds]);
  if (w <= 0 || h <= 0)
    return shim_creation_fail("shell_native_construction_bounds_unavailable");
  int handle = shim_table_alloc();
  if (!handle) return 0;
  shim_slot_get(handle)->context_kind = kind;
  shim_ext_adopt_pending(handle);
  shim_client_init();
  /* A secure page gets no WebMCP polyfill: nothing in it reaches Gormlin. */
  cef_dictionary_value_t* extra = shim_kind_is_host_readable(kind)
      ? shim_webmcp_extra_or_fail(WEBMCP_KIND_PAGE, handle) : NULL;
  if (!extra && kind != SHIM_CONTEXT_SECURE) return 0;
  shim_mac_content_t* r = shim_mac_content_reserve(handle);
  if (!r) { shim_table_free(handle); return 0; }
  r->x = x; r->y = y; r->width = w; r->height = h;
  page_view_delegate_t* delegate = (page_view_delegate_t*)shim_nav_rc_new(
      sizeof(cef_browser_view_delegate_t), sizeof(*delegate));
  if (!delegate) {
    shim_table_free(handle);
    return shim_creation_fail("browser_view_delegate_allocation_failed");
  }
  delegate->handle = handle;
  delegate->api.on_browser_created = view_browser_created;
  delegate->api.on_browser_destroyed = view_browser_destroyed;
  delegate->api.on_popup_browser_view_created = view_popup_created;
  delegate->api.get_browser_runtime_style = view_style;
  delegate->api.get_chrome_toolbar_type = view_toolbar;
  cef_browser_settings_t settings;
  cef_string_t target;
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  settings.background_color = 0xFFFFFFFF; /* web default canvas */
  shim_page_no_zoom_bubble(&settings);
  shim_set_str(&target, url, len);
  cef_client_t* client = shim_client();
  client->base.add_ref(&client->base);
  context->base.base.add_ref(&context->base.base);
  cef_browser_view_t* view = p_cef_browser_view_create(
      client, &target, &settings, extra, context, &delegate->api);
  if (!view) {
    shim_table_free(handle);
    return shim_creation_fail("browser_view_create_failed");
  }
  const char* cause = "none";
  if (!shim_mac_page_window_build(handle, view, w, h, &cause)) {
    view->base.base.release(&view->base.base);
    shim_mac_page_receipt("create_failed", handle, 0, 0, x, y, w, h, cause);
    shim_table_free(handle);
    return shim_creation_fail(cause);
  }
  shim_mac_content_input_install();
  r = shim_mac_content_get(handle);
  if (!r) return shim_creation_fail("browser_retired_during_page_window_setup");
  shim_mac_content_refresh(r);
  shim_mac_request_stage_rect();
  shim_mac_page_receipt_record("content_created", r, "chrome_style_view_in_own_window");
  return handle;
}
