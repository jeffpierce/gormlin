//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_canvas.h"
#include "include/cef_color_ids.h"

#ifdef _WIN32
#include "shim_lifecycle.h"
#include "shim_page_close_destroy_windows.h" /* shim_page_close_destroy_asked */
#endif

extern void goCefPageCanvas(int handle, int browser_id, int phase, int kind,
                           int outcome, unsigned int before, unsigned int theme,
                           unsigned int applied, const char* cause);
extern char* goCefPageCanvasRequest(int stage, int id, const char* result, int size);
extern int goCefPageCanvasScheme(const char* result, int size);

enum { CREATED = 1, COMMITTED, RENDERER_PROBE, LOAD_FALLBACK };
enum { PREPAINT = 1, BLANK, GORMLIN, WEB_PENDING, WEB_LIGHT, WEB_DARK, UNMANAGED_CHROME };
enum { APPLIED = 1, KEPT, UNAVAILABLE, PROBE_FAILED, PROBE_ABANDONED };
enum { FRAME_TREE = 1, ISOLATED_WORLD, READ_SCHEME };
enum { MAX_REPLY_BYTES = 65536 };

typedef struct shim_page_canvas_state {
  cef_dev_tools_message_observer_t api;
  cef_registration_t* registration;
  int handle, browser_id, pending, stage, loaded, failed;
} page_canvas_state_t;

/* Reserved above the branding observer's 0x50xxxxxx IDs. UI-thread owned.
 * Never reuse a request ID on navigation, even after retiring its observer. */
static int next_request = 0x51000000;

static void paint(cef_browser_t* browser, int phase, int kind, const char* cause) {
  int id = browser->get_identifier(browser);
  int handle = shim_table_find_by_browser_id(id);
  if (!handle && phase == CREATED) {
    shim_slot_t* pending = shim_slot_get(g_pending_handle);
    if (pending && !pending->retiring &&
        (!pending->browser_id || pending->browser_id == id))
      handle = pending->handle;
  }
  browser->base.add_ref(&browser->base); /* CEF consumes the argument ref. */
  cef_browser_view_t* view = p_cef_browser_view_get_for_browser(browser);
  if (!view) {
    goCefPageCanvas(handle, id, phase, kind, UNAVAILABLE, 0, 0, 0, "browser_view_not_found");
    return;
  }

  /* Chrome-style CEF leaves the renderer base transparent. Start web
   * documents on white at commit so default dark text can paint immediately.
   * Author backgrounds still paint above this view. */
  cef_color_t target = (kind == WEB_PENDING || kind == WEB_LIGHT || kind == UNMANAGED_CHROME)
      ? 0xFFFFFFFFu : SHIM_PAGE_PALETTE_ARGB;
  cef_color_t before = view->base.get_background_color(&view->base);
  cef_color_t theme = view->base.get_theme_color(&view->base, CEF_ColorPrimaryBackground);
  if (before != target) view->base.set_background_color(&view->base, target);
  cef_color_t after = view->base.get_background_color(&view->base);
  view->base.base.release(&view->base.base);
  int outcome = after != target ? UNAVAILABLE : (before == after ? KEPT : APPLIED);
  goCefPageCanvas(handle, id, phase, kind, outcome, before, theme, after,
                 after != target ? "background_color_readback_mismatch" : cause);
}

static page_canvas_state_t* canvas_for(cef_browser_t* browser) {
  if (!browser) return NULL;
  shim_slot_t* slot = shim_slot_get(shim_table_find_by_browser_id(browser->get_identifier(browser)));
  return slot && !slot->retiring ? slot->page_canvas : NULL;
}

static void probe_failed(page_canvas_state_t* state, cef_browser_t* browser, const char* cause) {
  state->pending = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
                 PROBE_FAILED, 0, 0, 0, cause);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

/* Whether this page's close was asked and has not been declined or finished:
 * the ask record lives in shim_page_close_owner_windows.c and is retired when
 * the person chooses Stay and when the window is destroyed. */
static int close_asked(page_canvas_state_t* state) {
#ifdef _WIN32
  return shim_page_close_destroy_asked(state->handle,
      shim_lifecycle_creation_key(state->handle));
#else
  (void)state;
  return 0;
#endif
}

/* A page whose close is in flight loses its DevTools agent before it reports
 * the probe result (measured 5.5-19 ms after cef.close.page_asked on
 * 2026-11-29). The close is doing its job: the probe is abandoned with the
 * page, not failed. */
static void probe_abandoned(page_canvas_state_t* state, cef_browser_t* browser, const char* cause) {
  state->pending = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
                 PROBE_ABANDONED, 0, 0, 0, cause);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static void submit(page_canvas_state_t* state, cef_browser_t* browser,
                   int stage, const char* reply, int size) {
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) {
    probe_failed(state, browser, "browser_host_unavailable");
    return;
  }
  if (next_request == 0x51FFFFFF) next_request = 0x51000000;
  int id = ++next_request;
  char* request = goCefPageCanvasRequest(stage, id, reply, size);
  int request_valid = request != NULL;
  state->stage = stage;
  state->pending = id;
  int accepted = request && host->send_dev_tools_message &&
      host->send_dev_tools_message(host, request, strlen(request));
  free(request);
  host->base.release(&host->base);
  /* Sending can deliver a reply reentrantly. Recheck both lifetime and ID. */
  if (!accepted && canvas_for(browser) == state && state->pending == id)
    probe_failed(state, browser, request_valid ? "paint_probe_submission_failed"
                                               : "paint_probe_request_invalid");
}

/* CEF's adapter calls every observer callback, including agent attach. */
static int CEF_CALLBACK message(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const void* data, size_t size) {
  (void)self; (void)data; (void)size;
  if (browser) browser->base.release(&browser->base);
  return 0; /* Let CEF dispatch method results to result. */
}

static void CEF_CALLBACK event(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const cef_string_t* method,
    const void* params, size_t size) {
  (void)self; (void)method; (void)params; (void)size;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK attached(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser) {
  (void)self;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK result(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, int id, int success, const void* reply, size_t size) {
  page_canvas_state_t* state = (page_canvas_state_t*)self;
  if (canvas_for(browser) != state || state->pending != id) goto done;
  state->pending = 0;
  if (!success) {
    probe_failed(state, browser, "paint_probe_protocol_error");
  } else if (size > MAX_REPLY_BYTES) {
    probe_failed(state, browser, "paint_probe_reply_too_large");
  } else if (state->stage != READ_SCHEME) {
    submit(state, browser, state->stage + 1, reply, (int)size);
  } else {
    int scheme = goCefPageCanvasScheme(reply, (int)size);
    if (scheme == 0) probe_failed(state, browser, "paint_probe_scheme_unavailable");
    else paint(browser, RENDERER_PROBE, (scheme & 1) ? WEB_LIGHT : WEB_DARK,
               scheme <= 2 ? "first_paint_observed" : "post_load_animation_frame");
  }
done:
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK detached(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser) {
  page_canvas_state_t* state = (page_canvas_state_t*)self;
  if (canvas_for(browser) == state && state->pending) {
    if (close_asked(state)) probe_abandoned(state, browser, "paint_probe_page_closing");
    else probe_failed(state, browser, "paint_probe_target_detached");
  }
  if (browser) browser->base.release(&browser->base);
}

static page_canvas_state_t* observe(shim_slot_t* slot, cef_browser_host_t* host) {
  if (!host->add_dev_tools_message_observer || !host->send_dev_tools_message) return NULL;
  page_canvas_state_t* state = (page_canvas_state_t*)shim_nav_rc_new(
      sizeof(cef_dev_tools_message_observer_t), sizeof(*state));
  if (!state) return NULL;
  state->handle = slot->handle;
  state->browser_id = slot->browser_id;
  state->api.on_dev_tools_message = message;
  state->api.on_dev_tools_method_result = result;
  state->api.on_dev_tools_event = event;
  state->api.on_dev_tools_agent_attached = attached;
  state->api.on_dev_tools_agent_detached = detached;
  state->api.base.add_ref(&state->api.base); /* transfer the call reference */
  state->registration = host->add_dev_tools_message_observer(host, &state->api);
  if (!state->registration) {
    state->api.base.release(&state->api.base);
    return NULL;
  }
  return state;
}

static int page_kind(cef_frame_t* frame) {
  cef_string_userfree_t url = frame->get_url(frame);
  int kind = WEB_PENDING;
  if (!url || !url->length) kind = BLANK;
  else if (shim_utf16_has_prefix(url->str, (int)url->length, "gormlin://")) kind = GORMLIN;
  else if ((shim_utf16_has_prefix(url->str, (int)url->length, "about:blank") &&
            (url->length == 11 || url->str[11] == '#' || url->str[11] == '?')) ||
           shim_utf16_has_prefix(url->str, (int)url->length, "chrome://newtab/")) kind = BLANK;
  if (url) p_cef_string_userfree_utf16_free(url);
  return kind;
}

void shim_page_canvas_apply(cef_browser_t* browser, cef_frame_t* frame) {
  if (!browser || !p_cef_browser_view_get_for_browser) return;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return;
  if (host->get_runtime_style(host) != CEF_RUNTIME_STYLE_CHROME) goto done;
  int id = browser->get_identifier(browser);
  int handle = shim_table_find_by_browser_id(id);
  shim_slot_t* slot = shim_slot_get(handle);
  if (frame && (!slot || !shim_kind_is_page(slot->context_kind))) {
    paint(browser, COMMITTED, UNMANAGED_CHROME, "legacy_web_background");
    goto done;
  }

  int kind = frame ? page_kind(frame) : PREPAINT;
  page_canvas_state_t* state = slot ? slot->page_canvas : NULL;
  if (state) state->pending = state->loaded = state->failed = 0;
  paint(browser, frame ? COMMITTED : CREATED, kind,
        kind == WEB_PENDING ? "web_scheme_pending_light_backing" : NULL);
  if (kind != WEB_PENDING) goto done;

  slot = shim_slot_get(handle);
  if (!slot || slot->retiring) goto done;
  if (!state) {
    state = observe(slot, host);
    slot = shim_slot_get(handle);
    if (slot && !slot->retiring) slot->page_canvas = state;
    else if (state) {
      state->registration->base.release(&state->registration->base);
      state->api.base.release(&state->api.base);
      goto done;
    }
  }
  if (state) submit(state, browser, FRAME_TREE, NULL, 0);
  else goCefPageCanvas(handle, id, RENDERER_PROBE, WEB_PENDING, PROBE_FAILED,
                      0, 0, 0, "paint_probe_observer_unavailable");

done:
  host->base.release(&host->base);
}

void shim_page_canvas_load_end(cef_browser_t* browser, cef_frame_t* frame) {
  if (page_kind(frame) != WEB_PENDING) return;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || !shim_kind_is_page(slot->context_kind)) return;
  page_canvas_state_t* state = slot->page_canvas;
  if (!state) {
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "paint_probe_observer_unavailable");
    return;
  }
  state->loaded = 1;
  if (state->failed) {
    state->failed = 0;
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "paint_probe_retry_after_load");
    submit(state, browser, FRAME_TREE, NULL, 0);
  }
}

void shim_page_canvas_retire(shim_slot_t* slot) {
  page_canvas_state_t* state = slot->page_canvas;
  if (!state) return;
  slot->page_canvas = NULL;
  state->registration->base.release(&state->registration->base);
  state->api.base.release(&state->api.base);
}
