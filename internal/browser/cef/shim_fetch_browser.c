//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_slot_state.h"

/* Windowless browsers for the agent web_fetch tool. Each one gets its own
 * client (so popups, downloads and rendering are decided here and the
 * daily-driver client is untouched) and its own in-memory request context
 * (empty cache_path: no cookies, cache, logins or storage reach disk, and
 * nothing is shared with the content or shell profiles). Events go to Go as
 * SHIM_EV_FETCH_*; they never reach the tab fan-out. */

#define FETCH_VIEW_W 1280
#define FETCH_VIEW_H 800

static cef_client_t* g_fclient = NULL;
static cef_render_handler_t* g_frender = NULL;
static cef_life_span_handler_t* g_flife = NULL;
static cef_load_handler_t* g_fload = NULL;
static cef_download_handler_t* g_fdownload = NULL;
static cef_request_handler_t* g_frequest = NULL;

static int fetch_handle(cef_browser_t* browser) {
  if (browser == NULL || browser->get_identifier == NULL) return 0;
  return shim_table_find_by_browser_id(browser->get_identifier(browser));
}

static void CEF_CALLBACK f_view_rect(cef_render_handler_t* self,
                                     cef_browser_t* browser, cef_rect_t* rect) {
  (void)self;
  (void)browser;
  rect->x = 0;
  rect->y = 0;
  rect->width = FETCH_VIEW_W;
  rect->height = FETCH_VIEW_H;
}

static void CEF_CALLBACK f_paint(cef_render_handler_t* self, cef_browser_t* browser,
                                 cef_paint_element_type_t type, size_t n,
                                 cef_rect_t const* dirty, const void* buffer,
                                 int width, int height) {
  (void)self; (void)browser; (void)type; (void)n; (void)dirty;
  (void)buffer; (void)width; (void)height; /* pixels are never used */
}

static int CEF_CALLBACK f_before_popup(
    cef_life_span_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    int popup_id, const cef_string_t* target_url,
    const cef_string_t* target_frame_name,
    cef_window_open_disposition_t disposition, int user_gesture,
    const cef_popup_features_t* features, cef_window_info_t* window_info,
    cef_client_t** client, cef_browser_settings_t* settings,
    cef_dictionary_value_t** extra_info, int* no_javascript_access) {
  int h;
  (void)self; (void)frame; (void)popup_id; (void)target_url;
  (void)target_frame_name; (void)disposition; (void)user_gesture;
  (void)features; (void)window_info; (void)client; (void)settings;
  (void)extra_info; (void)no_javascript_access;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_POPUP, NULL, 0);
  return 1; /* cancel: popups are refused */
}

static void CEF_CALLBACK f_after_created(cef_life_span_handler_t* self,
                                         cef_browser_t* browser) {
  shim_slot_t* slot;
  (void)self;
  if (g_pending_handle == 0 || browser == NULL) return;
  slot = shim_slot_get(g_pending_handle);
  if (!slot || slot->retiring || slot->browser != NULL) return;
  browser->base.add_ref(&browser->base);
  slot->browser = browser;
  slot->browser_id = browser->get_identifier(browser);
}

static int CEF_CALLBACK f_do_close(cef_life_span_handler_t* self,
                                   cef_browser_t* browser) {
  (void)self;
  (void)browser;
  return 0; /* windowless: CEF destroys it */
}

static void CEF_CALLBACK f_before_close(cef_life_span_handler_t* self,
                                        cef_browser_t* browser) {
  int h;
  (void)self;
  h = fetch_handle(browser);
  if (h == 0) return;
  shim_table_free(h);
  shim_emit_event(h, SHIM_EV_FETCH_CLOSED, NULL, 0);
}

static void CEF_CALLBACK f_load_end(cef_load_handler_t* self,
                                    cef_browser_t* browser, cef_frame_t* frame,
                                    int status) {
  int h;
  (void)self;
  if (frame == NULL || !frame->is_main(frame)) return;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_LOADEND, NULL, status);
}

static void CEF_CALLBACK f_load_error(cef_load_handler_t* self,
                                      cef_browser_t* browser, cef_frame_t* frame,
                                      cef_errorcode_t code,
                                      const cef_string_t* text,
                                      const cef_string_t* url) {
  int h;
  (void)self; (void)text; (void)url;
  if (frame == NULL || !frame->is_main(frame)) return;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_LOADERROR, NULL, (int)code);
}

static int CEF_CALLBACK f_can_download(cef_download_handler_t* self,
                                       cef_browser_t* browser,
                                       const cef_string_t* url,
                                       const cef_string_t* method) {
  int h;
  (void)self; (void)url; (void)method;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_DOWNLOAD, NULL, 0);
  return 0;
}

static int CEF_CALLBACK f_before_download(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, const cef_string_t* name,
    cef_before_download_callback_t* callback) {
  int h;
  (void)self; (void)item; (void)name; (void)callback;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_DOWNLOAD, NULL, 0);
  return 0; /* never continued: the download is cancelled */
}

static void CEF_CALLBACK f_render_gone(cef_request_handler_t* self,
                                       cef_browser_t* browser,
                                       cef_termination_status_t status,
                                       int error_code,
                                       const cef_string_t* error_string) {
  int h;
  (void)self; (void)error_code; (void)error_string;
  h = fetch_handle(browser);
  if (h != 0) shim_emit_event(h, SHIM_EV_FETCH_RENDERGONE, NULL, (int)status);
}

/* Getters transfer one reference to CEF. */
#define FETCH_GETTER(name, type, global)                  \
  static type* CEF_CALLBACK name(cef_client_t* self) {    \
    (void)self;                                           \
    global->base.add_ref(&global->base);                  \
    return global;                                        \
  }
FETCH_GETTER(f_get_render, cef_render_handler_t, g_frender)
FETCH_GETTER(f_get_life, cef_life_span_handler_t, g_flife)
FETCH_GETTER(f_get_load, cef_load_handler_t, g_fload)
FETCH_GETTER(f_get_download, cef_download_handler_t, g_fdownload)
FETCH_GETTER(f_get_request, cef_request_handler_t, g_frequest)

static void fetch_client_init(void) {
  if (g_fclient != NULL) return;
  g_fclient = (cef_client_t*)shim_rc_new(sizeof(cef_client_t));
  g_frender = (cef_render_handler_t*)shim_rc_new(sizeof(cef_render_handler_t));
  g_flife = (cef_life_span_handler_t*)shim_rc_new(sizeof(cef_life_span_handler_t));
  g_fload = (cef_load_handler_t*)shim_rc_new(sizeof(cef_load_handler_t));
  g_fdownload = (cef_download_handler_t*)shim_rc_new(sizeof(cef_download_handler_t));
  g_frequest = (cef_request_handler_t*)shim_rc_new(sizeof(cef_request_handler_t));
  g_frender->get_view_rect = f_view_rect;
  g_frender->on_paint = f_paint;
  g_flife->on_before_popup = f_before_popup;
  g_flife->on_after_created = f_after_created;
  g_flife->do_close = f_do_close;
  g_flife->on_before_close = f_before_close;
  g_fload->on_load_end = f_load_end;
  g_fload->on_load_error = f_load_error;
  g_fdownload->can_download = f_can_download;
  g_fdownload->on_before_download = f_before_download;
  g_frequest->on_render_process_terminated = f_render_gone;
  g_fclient->get_render_handler = f_get_render;
  g_fclient->get_life_span_handler = f_get_life;
  g_fclient->get_load_handler = f_get_load;
  g_fclient->get_download_handler = f_get_download;
  g_fclient->get_request_handler = f_get_request;
  g_fclient->on_process_message_received = shim_read_client_process_message;
}

/* The browser's actual context must be neither the content nor the shell
 * profile, must not share storage with them, and must be in memory. */
static int fetch_context_isolated(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  cef_request_context_t* actual;
  cef_string_userfree_t path;
  int isolated = 0, k;
  if (host == NULL) return 0;
  actual = host->get_request_context(host);
  if (actual != NULL) {
    isolated = 1;
    for (k = 1; k <= 2; k++) {
      cef_request_context_t* other = shim_context_for_kind(k);
      if (other == NULL) {
        isolated = 0;
        break;
      }
      /* is_same / is_sharing_with each consume one reference. */
      other->base.base.add_ref(&other->base.base);
      if (actual->is_same(actual, other)) isolated = 0;
      other->base.base.add_ref(&other->base.base);
      if (actual->is_sharing_with(actual, other)) isolated = 0;
    }
    path = actual->get_cache_path(actual);
    if (path != NULL) {
      if (path->length != 0) isolated = 0;
      p_cef_string_userfree_utf16_free((void*)path);
    }
    actual->base.base.release(&actual->base.base);
  }
  host->base.release(&host->base);
  return isolated;
}

int shim_create_fetch_browser(const unsigned short* url, int url_len) {
  cef_request_context_settings_t rs;
  cef_request_context_t* context;
  cef_window_info_t wi;
  cef_browser_settings_t bs;
  cef_string_t u;
  cef_browser_t* browser;
  int handle, previous;
  shim_creation_begin();
  if (!p_cef_browser_host_create_browser_sync ||
      !p_cef_request_context_create_context)
    return shim_creation_fail("cef_browser_create_api_unavailable");
  fetch_client_init();
  memset(&rs, 0, sizeof(rs));
  rs.size = sizeof(rs); /* cache_path left empty: in memory, nothing persisted */
  context = p_cef_request_context_create_context(&rs, NULL);
  if (context == NULL) return shim_creation_fail("fetch_context_create_failed");
  handle = shim_table_alloc();
  if (handle == 0) {
    context->base.base.release(&context->base.base);
    return 0;
  }
  shim_slot_get(handle)->context_kind = 3;
  memset(&wi, 0, sizeof(wi));
  wi.size = sizeof(wi);
  wi.runtime_style = CEF_RUNTIME_STYLE_ALLOY;
  wi.windowless_rendering_enabled = 1;
  wi.bounds.width = FETCH_VIEW_W;
  wi.bounds.height = FETCH_VIEW_H;
  memset(&bs, 0, sizeof(bs));
  bs.size = sizeof(bs);
  bs.windowless_frame_rate = 5;
  shim_set_str(&u, url, url_len);
  g_fclient->base.add_ref(&g_fclient->base); /* consumed by the call */
  previous = g_pending_handle;
  g_pending_handle = handle;
  /* The call consumes our only context reference; the browser owns it. */
  browser = p_cef_browser_host_create_browser_sync(&wi, g_fclient, &u, &bs,
                                                   NULL, context);
  g_pending_handle = previous;
  if (browser == NULL) {
    shim_table_free(handle);
    return shim_creation_fail("cef_fetch_browser_creation_failed");
  }
  {
    shim_slot_t* slot = shim_slot_get(handle);
    if (slot && !slot->retiring && slot->browser == NULL) {
      slot->browser = browser; /* keeps the returned reference */
      slot->browser_id = browser->get_identifier(browser);
    } else {
      browser->base.release(&browser->base);
    }
  }
  browser = shim_table_get(handle);
  if (browser == NULL) return shim_creation_fail("fetch_browser_retired_during_creation");
  if (!fetch_context_isolated(browser)) {
    shim_close_fetch_browser(handle);
    return shim_creation_fail("fetch_context_not_isolated");
  }
  return handle;
}

void shim_close_fetch_browser(int handle) {
  cef_browser_t* br = shim_table_get(handle);
  cef_browser_host_t* host;
  if (br == NULL) return;
  host = br->get_host(br);
  if (host == NULL) return;
  host->close_browser(host, 1);
  host->base.release(&host->base);
}
