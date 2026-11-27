//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_debug.h"

/* Target URLs of allowed popups, kept from on_before_popup until the popup's
 * browser exists so popup_opened names where it was sent. Only the origin and
 * path are kept: the query and fragment never leave this table. */

#define REQ_MAX 16

typedef struct {
  int used, opener_id, opener_handle, popup_id, url_len;
  unsigned short url[SHIM_POPUP_URL_CAP];
} popup_request_t;

static popup_request_t g_requests[REQ_MAX];

/* Returns 0 when the table is full; the popup still opens, unrecorded. */
int shim_popup_request_note(int opener_id, int opener_handle, int popup_id,
                            const cef_string_t* url) {
  const unsigned short* s = url != NULL ? (const unsigned short*)url->str : NULL;
  int n = url != NULL && s != NULL ? (int)url->length : 0;
  for (int i = 0; i < n; i++)
    if (s[i] == '?' || s[i] == '#') { n = i; break; }
  if (n > SHIM_POPUP_URL_CAP) n = SHIM_POPUP_URL_CAP;
  for (int i = 0; i < REQ_MAX; i++) {
    popup_request_t* r = &g_requests[i];
    if (r->used) continue;
    r->used = 1;
    r->opener_id = opener_id;
    r->opener_handle = opener_handle;
    r->popup_id = popup_id;
    r->url_len = n;
    if (n > 0) memcpy(r->url, s, (size_t)n * sizeof(unsigned short));
    return 1;
  }
  return 0;
}

/* Moves the request's URL into out (SHIM_POPUP_URL_CAP units). popup_id < 0
 * takes the opener's request only when it has exactly one. Returns the length,
 * or -1 when no single request matches. */
int shim_popup_request_take(int opener_id, int popup_id, unsigned short* out) {
  popup_request_t* hit = NULL;
  int n;
  for (int i = 0; i < REQ_MAX; i++) {
    popup_request_t* r = &g_requests[i];
    if (!r->used || r->opener_id != opener_id) continue;
    if (popup_id >= 0 && r->popup_id != popup_id) continue;
    if (hit != NULL) return -1; /* two pending from this opener: not this one's to guess */
    hit = r;
  }
  if (hit == NULL) return -1;
  n = hit->url_len;
  if (n > 0) memcpy(out, hit->url, (size_t)n * sizeof(unsigned short));
  memset(hit, 0, sizeof(*hit));
  return n;
}

/* Drops one aborted request, every request of an opener browser (popup_id < 0),
 * or every request of a tab handle (opener_handle != 0). */
void shim_popup_request_drop(int opener_id, int popup_id, int opener_handle) {
  for (int i = 0; i < REQ_MAX; i++) {
    popup_request_t* r = &g_requests[i];
    int hit = r->used && ((opener_handle != 0 && r->opener_handle == opener_handle) ||
                          (r->opener_id == opener_id && (popup_id < 0 || r->popup_id == popup_id)));
    if (hit) memset(r, 0, sizeof(*r));
  }
}

/* Emits popup_opened with the target origin and path from the popup's request
 * (matched by the frame's popup id, else the opener's only pending request),
 * else CEF's main-frame URL. aux = browser id | url source << 24. */
void shim_popup_emit_opened(cef_browser_t* browser, int opener_handle, int opener, int popup_id, int id) {
  static unsigned short buf[SHIM_POPUP_URL_CAP];
  cef_string_t target;
  cef_frame_t* frame;
  cef_string_userfree_t url = NULL;
  int n = shim_popup_request_take(opener, popup_id, buf);
  if (n >= 0) {
    shim_set_str(&target, buf, n);
    shim_page_debug_popup(browser, NULL, &target, popup_id, 0, -1, "opened_as_window", "native_popup_created");
    shim_emit_event(opener_handle, SHIM_EV_POPUP_OPENED, &target,
                    (id & 0xffffff) | ((popup_id >= 0 ? 1 : 2) << 24));
    return;
  }
  frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    url = frame->get_url(frame);
    frame->base.release(&frame->base);
  }
  shim_page_debug_popup(browser, NULL, url, popup_id, 0, -1, "opened_as_window", "native_popup_created");
  shim_emit_event(opener_handle, SHIM_EV_POPUP_OPENED, url,
                  (id & 0xffffff) | ((url != NULL && url->length > 0 ? 3 : 0) << 24));
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
}
