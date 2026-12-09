//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_canvas.h"
#include "shim_page_canvas_bridge.h"
#include "include/cef_color_ids.h"

#ifdef _WIN32
#include "shim_lifecycle.h"
#include "shim_page_close_destroy_windows.h"
#endif

extern void goCefPageCanvas(int handle, int browser_id, int phase, int kind,
    int outcome, unsigned int before, unsigned int theme, unsigned int applied,
    const char* cause);
extern int goCefPageCanvasScheme(const char* result, int size);

enum { CREATED = 1, COMMITTED, RENDERER_PROBE, LOAD_FALLBACK };
enum { PREPAINT = 1, BLANK, GORMLIN, WEB_PENDING, WEB_LIGHT, WEB_DARK, UNMANAGED_CHROME };
enum { APPLIED = 1, KEPT, UNAVAILABLE, PROBE_FAILED, PROBE_ABANDONED };
enum { MAX_REQUEST = 0x51FFFFFF };

typedef struct shim_page_canvas_state {
  int handle, browser_id, pending, loaded, failed;
} page_canvas_state_t;

static int next_request = 0x51000000;

static void paint(cef_browser_t* browser, int phase, int kind, const char* cause) {
  int id = browser->get_identifier(browser);
  int handle = shim_table_find_by_browser_id(id);
  if (!handle && phase == CREATED) {
    shim_slot_t* pending = shim_slot_get(g_pending_handle);
    if (pending && !pending->retiring && (!pending->browser_id || pending->browser_id == id))
      handle = pending->handle;
  }
  browser->base.add_ref(&browser->base);
  cef_browser_view_t* view = p_cef_browser_view_get_for_browser(browser);
  if (!view) {
    goCefPageCanvas(handle, id, phase, kind, UNAVAILABLE, 0, 0, 0, "browser_view_not_found");
    return;
  }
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

static int close_asked(page_canvas_state_t* state) {
#ifdef _WIN32
  return shim_page_close_destroy_asked(state->handle, shim_lifecycle_creation_key(state->handle));
#else
  (void)state;
  return 0;
#endif
}

static void probe_failed(page_canvas_state_t* state, cef_browser_t* browser, const char* cause) {
  state->pending = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_FAILED, 0, 0, 0, cause);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static void probe_abandoned(page_canvas_state_t* state, cef_browser_t* browser, const char* cause) {
  state->pending = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_ABANDONED, 0, 0, 0, cause);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static void submit(page_canvas_state_t* state, cef_browser_t* browser, cef_frame_t* frame) {
  cef_process_message_t* message;
  cef_list_value_t* args;
  if (frame == NULL || frame->send_process_message == NULL) {
    probe_failed(state, browser, "renderer_frame_unavailable");
    return;
  }
  if (next_request == MAX_REQUEST) next_request = 0x51000000;
  int id = ++next_request;
  message = shim_read_message("gormlin.page_canvas.probe.v1", 1);
  args = message != NULL && message->get_argument_list != NULL
      ? message->get_argument_list(message) : NULL;
  if (args == NULL || !args->set_int(args, 0, id)) {
    if (args) args->base.release(&args->base);
    if (message) message->base.release(&message->base);
    probe_failed(state, browser, "renderer_probe_message_unavailable");
    return;
  }
  args->base.release(&args->base);
  state->pending = id;
  frame->send_process_message(frame, PID_RENDERER, message);
}

void shim_page_canvas_renderer_result(cef_browser_t* browser, int request_id,
                                      int scheme, int cause_code) {
  page_canvas_state_t* state = canvas_for(browser);
  if (state == NULL || state->pending != request_id) return;
  if (cause_code != 0) {
    static const char* causes[] = {"", "renderer_context_unavailable",
      "renderer_report_callback_unavailable", "renderer_script_eval_failed"};
    const char* cause = cause_code >= 1 && cause_code <= 3 ? causes[cause_code] : "renderer_unknown_cause";
    if (close_asked(state)) probe_abandoned(state, browser, "paint_probe_page_closing");
    else probe_failed(state, browser, cause);
    return;
  }
  char value[2] = {(char)('0' + scheme), '\0'};
  int decoded = goCefPageCanvasScheme(value, 1);
  if (decoded == 0) {
    probe_failed(state, browser, "paint_probe_scheme_unavailable");
    return;
  }
  state->pending = 0;
  paint(browser, RENDERER_PROBE, (decoded & 1) ? WEB_LIGHT : WEB_DARK,
      decoded <= 2 ? "first_paint_observed" : "post_load_animation_frame");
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
    state = (page_canvas_state_t*)calloc(1, sizeof(*state));
    if (state) {
      state->handle = handle;
      state->browser_id = id;
      slot->page_canvas = state;
    }
  }
  if (state) submit(state, browser, frame);
  else goCefPageCanvas(handle, id, RENDERER_PROBE, WEB_PENDING, PROBE_FAILED,
      0, 0, 0, "paint_probe_state_unavailable");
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
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "renderer_probe_state_unavailable");
    return;
  }
  state->loaded = 1;
  if (state->failed) {
    state->failed = 0;
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "paint_probe_retry_after_load");
    submit(state, browser, frame);
  }
}

void shim_page_canvas_retire(shim_slot_t* slot) {
  page_canvas_state_t* state = slot->page_canvas;
  if (state && state->pending) {
    goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
        PROBE_ABANDONED, 0, 0, 0, "renderer_context_retired_before_probe_result");
  }
  free(state);
  slot->page_canvas = NULL;
}
