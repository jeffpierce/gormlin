//go:build windows || darwin || linux

#include "shim_internal.h"

static unsigned short lower(unsigned short c) {
  return c >= 'A' && c <= 'Z' ? (unsigned short)(c + 32) : c;
}

/* Preserve the established top-origin setting coordinate. This is not used
 * as initiating-document authority for app links. */
static int top_origin(const cef_string_t* url, unsigned short* out) {
  size_t i, end, n;
  if (url == NULL || url->str == NULL) return 0;
  n = url->length;
  for (i = 1; i + 2 < n; i++)
    if (url->str[i] == ':' && url->str[i + 1] == '/' && url->str[i + 2] == '/') break;
  if ((i != 4 && i != 5) || i + 2 >= n) return 0;
  for (size_t k = 0; k < 4; k++) if (lower(url->str[k]) != (unsigned short)"http"[k]) return 0;
  if (i == 5 && lower(url->str[4]) != 's') return 0;
  for (end = i + 3; end < n; end++)
    if (url->str[end] == '/' || url->str[end] == '?' || url->str[end] == '#') break;
  if (end == i + 3 || end > PP_URL_CAP) return 0;
  memcpy(out, url->str, end * sizeof(unsigned short));
  return (int)end;
}

int shim_pp_target_fill(pp_target_t* t, cef_browser_t* browser, int handle,
    int media, uint32_t requested, const cef_string_t* origin) {
  cef_browser_host_t* host = NULL;
  cef_frame_t* frame = NULL;
  memset(t, 0, sizeof(*t));
  t->handle = handle;
  t->browser_id = browser != NULL ? browser->get_identifier(browser) : -1;
  t->media = media;
  t->requested = requested;
  shim_lifecycle_browser_t* native = shim_lifecycle_find_browser(browser);
  if (native != NULL) {
    t->epoch = native->epoch; t->browser_key = native->token;
    t->profile = native->profile; t->kind = native->kind;
  }
  if (browser != NULL && browser->get_host != NULL) host = browser->get_host(browser);
  if (host != NULL) {
    if (host->get_request_context != NULL) t->context = host->get_request_context(host);
    host->base.release(&host->base);
  }
  if (t->context != NULL) shim_lifecycle_callbacks++;
  if (origin != NULL && origin->str != NULL && origin->length <= PP_URL_CAP) {
    memcpy(t->origin, origin->str, origin->length * sizeof(unsigned short));
    t->origin_len = (int)origin->length;
  }
  if (browser != NULL && browser->get_main_frame != NULL) frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    cef_string_userfree_t url = frame->get_url != NULL ? frame->get_url(frame) : NULL;
    t->top_len = top_origin(url, t->top);
    if (url != NULL) p_cef_string_userfree_utf16_free((void*)url);
    frame->base.release(&frame->base);
  }
  if (t->top_len == 0) {
    memcpy(t->top, t->origin, (size_t)t->origin_len * sizeof(unsigned short));
    t->top_len = t->origin_len;
  }
  return t->context != NULL && t->epoch != 0 && t->browser_key != 0 &&
      shim_kind_is_page(t->kind) && (t->kind != SHIM_CONTEXT_SECURE || t->profile != 0);
}

void shim_pp_target_retain(pp_target_t* out, const pp_target_t* source) {
  *out = *source;
  if (out->context != NULL) {
    out->context->base.base.add_ref(&out->context->base.base);
    shim_lifecycle_callbacks++;
  }
}

void shim_pp_target_release(pp_target_t* t) {
  cef_request_context_t* context = t->context;
  t->context = NULL;
  if (context == NULL) return;
  context->base.base.release(&context->base.base);
  if (shim_lifecycle_callbacks > 0) shim_lifecycle_callbacks--;
  shim_lifecycle_changed();
}

int shim_pp_context_equal(cef_request_context_t* a, cef_request_context_t* b) {
  if (a == NULL || b == NULL) return 0;
  if (a == b) return 1;
  if (a->is_same == NULL) return 0;
  b->base.base.add_ref(&b->base.base); /* is_same consumes its argument */
  return a->is_same(a, b);
}
