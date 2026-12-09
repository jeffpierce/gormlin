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
    const char* cause, int renderer_cause, const unsigned short* detail, int detail_len);

enum { CREATED = 1, COMMITTED, RENDERER_PROBE, LOAD_FALLBACK };
enum { PREPAINT = 1, BLANK, GORMLIN, WEB_PENDING, WEB_LIGHT, WEB_DARK, UNMANAGED_CHROME };
enum { APPLIED = 1, KEPT, UNAVAILABLE, PROBE_FAILED, PROBE_ABANDONED, PROBE_DISPATCHED, PROBE_TIMEOUT };
enum { MAX_REQUEST = 0x51FFFFFF, PROBE_DEADLINE_MS = 1200, MAX_PROBE_ATTEMPTS = 2 };

typedef struct shim_page_canvas_state {
  int handle, browser_id, pending, sent, loaded, failed, attempts;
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
    browser->base.release(&browser->base);
    goCefPageCanvas(handle, id, phase, kind, UNAVAILABLE, 0, 0, 0,
        "browser_view_not_found", 0, NULL, 0);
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
      after != target ? "background_color_readback_mismatch" : cause, 0, NULL, 0);
}

static page_canvas_state_t* canvas_for(cef_browser_t* browser) {
  if (!browser) return NULL;
  shim_slot_t* slot = shim_slot_get(
      shim_table_find_by_browser_id(browser->get_identifier(browser)));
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

static void probe_failed(page_canvas_state_t* state, cef_browser_t* browser,
    const char* cause, int renderer_cause,
    const unsigned short* detail, int detail_len) {
  state->pending = state->sent = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_FAILED, 0, 0, 0, cause, renderer_cause, detail, detail_len);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static void probe_abandoned(page_canvas_state_t* state, cef_browser_t* browser,
                            const char* cause) {
  state->pending = state->sent = 0;
  state->failed = 1;
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_ABANDONED, 0, 0, 0, cause, 0, NULL, 0);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static void probe_timeout(page_canvas_state_t* state, cef_browser_t* browser,
                          const char* cause) {
  state->pending = state->sent = 0;
  state->failed = 1;
  if (close_asked(state)) {
    probe_abandoned(state, browser, "page_closed_before_probe_result");
    return;
  }
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_TIMEOUT, 0, 0, 0, cause, 0, NULL, 0);
  if (state->loaded) paint(browser, LOAD_FALLBACK, WEB_PENDING, cause);
}

static int reserve_probe(page_canvas_state_t* state) {
  if (next_request == MAX_REQUEST) next_request = 0x51000000;
  state->pending = ++next_request;
  state->sent = 0;
  return state->pending;
}

static void submit(page_canvas_state_t* state, cef_browser_t* browser,
                   cef_frame_t* frame, const char* cause);

static cef_frame_t* current_main_frame(shim_slot_t* slot) {
  cef_browser_t* browser;
  cef_frame_t* frame;
  if (!slot || slot->retiring || !slot->browser || !slot->browser->get_main_frame) return NULL;
  browser = slot->browser;
  browser->base.add_ref(&browser->base);
  frame = browser->get_main_frame(browser);
  browser->base.release(&browser->base);
  return frame;
}

static void retry_current(page_canvas_state_t* state, cef_browser_t* browser,
                          cef_frame_t* frame, const char* cause) {
  if (!state || !state->pending || state->attempts >= MAX_PROBE_ATTEMPTS) return;
  if (state->sent) reserve_probe(state);
  submit(state, browser, frame, cause);
}

void shim_page_canvas_deadline_dispatch(int handle, int request_id) {
  shim_slot_t* slot = shim_slot_get(handle);
  page_canvas_state_t* state = slot && !slot->retiring ? slot->page_canvas : NULL;
  if (!state || state->pending != request_id || !state->sent) return;
  cef_browser_t* browser = slot->browser;
  if (state->attempts < MAX_PROBE_ATTEMPTS) {
    cef_frame_t* frame = current_main_frame(slot);
    if (frame) retry_current(state, browser, frame, "probe_deadline_retry_current_document");
    else probe_failed(state, browser, "probe_deadline_current_frame_unavailable", 0, NULL, 0);
    if (frame) frame->base.release(&frame->base);
  } else {
    probe_timeout(state, browser, "renderer_probe_timeout_live_page");
  }
}

void shim_page_canvas_deadline_failed(int handle, int request_id, const char* cause) {
  shim_slot_t* slot = shim_slot_get(handle);
  page_canvas_state_t* state = slot && !slot->retiring ? slot->page_canvas : NULL;
  if (state && state->pending == request_id && state->sent)
    probe_timeout(state, slot->browser, cause);
}
static void submit(page_canvas_state_t* state, cef_browser_t* browser,
                   cef_frame_t* frame, const char* cause) {
  cef_process_message_t* message;
  cef_list_value_t* args;
  int id;
  if (!state || state->pending <= 0 || state->sent) return;
  if (!frame || !frame->is_main || !frame->is_main(frame) || !frame->send_process_message) {
    probe_failed(state, browser, "renderer_frame_unavailable", 0, NULL, 0);
    return;
  }
  id = state->pending;
  message = shim_read_message("gormlin.page_canvas.probe.v1", 1);
  args = message && message->get_argument_list ? message->get_argument_list(message) : NULL;
  if (!args || !args->set_int(args, 0, id)) {
    if (args) args->base.release(&args->base);
    if (message) message->base.release(&message->base);
    probe_failed(state, browser, "renderer_probe_message_unavailable", 0, NULL, 0);
    return;
  }
  args->base.release(&args->base);
  state->sent = 1;
  state->attempts++;
  frame->send_process_message(frame, PID_RENDERER, message);
  goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
      PROBE_DISPATCHED, 0, 0, 0, cause, 0, NULL, 0);
  shim_page_canvas_schedule_deadline(state->handle, state->pending);
}

void shim_page_canvas_renderer_result(cef_browser_t* browser, int request_id,
    int scheme, int cause_code, const unsigned short* detail, int detail_len) {
  page_canvas_state_t* state = canvas_for(browser);
  if (!state || state->pending != request_id || !state->sent) return;
  if (cause_code == CANVAS_CAUSE_NONE &&
      (scheme < 1 || scheme > 4)) cause_code = CANVAS_CAUSE_INVALID_SCHEME;
  if (cause_code != CANVAS_CAUSE_NONE) {
    if (close_asked(state)) probe_abandoned(state, browser, "page_closed_before_probe_result");
    else probe_failed(state, browser, "renderer_probe_failed", cause_code, detail, detail_len);
    return;
  }
  state->pending = state->sent = 0;
  paint(browser, RENDERER_PROBE, (scheme & 1) ? WEB_LIGHT : WEB_DARK,
      scheme <= 2 ? "first_paint_observed" : "post_load_animation_frame");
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
  if (state) state->pending = state->sent = state->loaded = state->failed = state->attempts = 0;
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
  if (state) reserve_probe(state);
  else goCefPageCanvas(handle, id, RENDERER_PROBE, WEB_PENDING, PROBE_FAILED,
      0, 0, 0, "paint_probe_state_unavailable", 0, NULL, 0);
done:
  host->base.release(&host->base);
}

void shim_page_canvas_load_end(cef_browser_t* browser, cef_frame_t* frame) {
  int handle;
  shim_slot_t* slot;
  page_canvas_state_t* state;
  cef_frame_t* current;
  if (!browser || !frame || !frame->is_main || !frame->is_main(frame)) return;
  handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  slot = shim_slot_get(handle);
  if (!slot || !shim_kind_is_page(slot->context_kind)) return;
  current = current_main_frame(slot);
  if (!current) return;
  if (page_kind(current) != WEB_PENDING) goto done;
  state = slot->page_canvas;
  if (!state) {
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "renderer_probe_state_unavailable");
    goto done;
  }
  state->loaded = 1;
  if (state->failed) {
    state->failed = 0;
    state->attempts = 0;
    paint(browser, LOAD_FALLBACK, WEB_PENDING, "paint_probe_retry_after_load");
    reserve_probe(state);
    submit(state, browser, current, "post_load_fallback");
  } else if (state->pending && state->attempts < MAX_PROBE_ATTEMPTS) {
    retry_current(state, browser, current, "probe_load_end_retry_current_document");
  } else if (state->pending) {
    probe_timeout(state, browser, "renderer_probe_pending_at_load_end_retry_limit");
  }
done:
  current->base.release(&current->base);
}

void shim_page_canvas_retire(shim_slot_t* slot) {
  page_canvas_state_t* state = slot->page_canvas;
  if (state && state->pending)
    goCefPageCanvas(state->handle, state->browser_id, RENDERER_PROBE, WEB_PENDING,
        PROBE_ABANDONED, 0, 0, 0, "page_closed_before_probe_result", 0, NULL, 0);
  free(state);
  slot->page_canvas = NULL;
}
