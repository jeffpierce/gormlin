//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_permission_handler_capi.h"

/*
 * Deferred web-page permission requests. A page asks (camera, mic, location,
 * notifications, clipboard, ...) and CEF waits on a callback; the shim keeps
 * that callback in this table and hands the request to Go, which answers from
 * the stored per-origin decision or after the project lead's prompt in Gormlin's own UI.
 * Two CEF paths feed it: on_show_permission_prompt (prompt) and
 * on_request_media_access_permission (getUserMedia, screen capture).
 *
 * All access is on the CEF UI thread. An entry ends exactly once: answered by
 * shim_page_permission_respond, withdrawn when CEF dismisses the prompt, or
 * cancelled when its browser closes. Each path clears the entry before it
 * calls into CEF or Go, so a re-entrant callback cannot settle it again.
 * Every end is followed by shim_pp_settle, so Chromium keeps no answer of its
 * own (shim_page_permission_chromium.c).
 */

extern void goCefPagePermissionRequest(int handle, unsigned long long request_id,
    int popup, int media, unsigned int requested,
    const unsigned short* origin, int origin_len, int embargo);
extern void goCefPagePermissionWithdrawn(int handle,
    unsigned long long request_id, int cause);

#define PP_MAX 64

typedef struct {
  unsigned long long id;
  uint64_t prompt_id;
  void* callback; /* owned: cef_permission_prompt_callback_t or cef_media_access_callback_t */
  pp_target_t target;
} pending_t;

static pending_t g_pending[PP_MAX];
static unsigned long long g_next_id = 1;

static pending_t* pending_by_id(unsigned long long id) {
  for (int i = 0; i < PP_MAX; i++)
    if (g_pending[i].callback != NULL && g_pending[i].id == id) return &g_pending[i];
  return NULL;
}

/* Clears the entry first (cont() re-enters on_dismiss_permission_prompt), then
 * settles CEF, releases, and settles Chromium's copy with mode.
 * decision: 1 accept, 2 deny, 3 dismiss, 0 release only. */
static void pending_finish(pending_t* p, int decision, int cause, int mode) {
  pending_t done = *p;
  memset(p, 0, sizeof(*p));
  if (done.target.media) {
    cef_media_access_callback_t* cb = (cef_media_access_callback_t*)done.callback;
    if (decision == 1) cb->cont(cb, done.target.requested);
    else if (decision != 0) cb->cancel(cb);
    cb->base.release(&cb->base);
  } else {
    cef_permission_prompt_callback_t* cb = (cef_permission_prompt_callback_t*)done.callback;
    if (decision == 1) cb->cont(cb, CEF_PERMISSION_RESULT_ACCEPT);
    else if (decision == 2) cb->cont(cb, CEF_PERMISSION_RESULT_DENY);
    else if (decision == 3) cb->cont(cb, CEF_PERMISSION_RESULT_DISMISS);
    cb->base.release(&cb->base);
  }
  shim_pp_settle(&done.target, done.id, cause, mode);
}

int shim_page_permission_request(cef_browser_t* browser, int handle,
    int popup, int media, uint64_t prompt_id, const cef_string_t* origin,
    uint32_t requested, void* callback) {
  pending_t* p = NULL;
  for (int i = 0; i < PP_MAX; i++)
    if (g_pending[i].callback == NULL) { p = &g_pending[i]; break; }
  if (p == NULL || callback == NULL) return 0;
  p->id = g_next_id++;
  p->prompt_id = prompt_id;
  p->callback = callback;
  shim_pp_target_fill(&p->target, browser, handle, media, requested, origin);
  /* Embargo counts left by earlier dismissals cannot outlive this request. */
  int embargo = shim_pp_embargo_clear(p->target.origin, p->target.origin_len);
  goCefPagePermissionRequest(handle, p->id, popup, media, (unsigned int)requested,
      origin != NULL ? (const unsigned short*)origin->str : NULL,
      origin != NULL ? (int)origin->length : 0, embargo);
  return 1;
}

int shim_page_permission_respond(unsigned long long request_id, int decision, int mode) {
  if (mode != PP_MODE_DEFAULT && mode != PP_MODE_ALLOW && mode != PP_MODE_ONCE) return -1;
  pending_t* p = pending_by_id(request_id);
  if (p == NULL) return 0;
  pending_finish(p, decision, PP_CAUSE_ANSWERED, mode);
  return 1;
}

/* CEF dismissed the prompt itself (navigation, tab change): nothing to settle.
 * A dismissal caused by our own cont() finds no entry: pending_finish cleared it. */
void shim_page_permission_withdraw_prompt(cef_browser_t* browser,
    uint64_t prompt_id, int result) {
  int id = browser != NULL ? browser->get_identifier(browser) : -1;
  (void)result;
  for (int i = 0; i < PP_MAX; i++) {
    pending_t* p = &g_pending[i];
    if (p->callback == NULL || p->target.media || p->target.browser_id != id ||
        p->prompt_id != prompt_id)
      continue;
    int handle = p->target.handle;
    unsigned long long request_id = p->id;
    pending_finish(p, 0, PP_CAUSE_WITHDRAWN, PP_MODE_LEAVE);
    goCefPagePermissionWithdrawn(handle, request_id, 1);
    return;
  }
}

/* The browser is closing: cancel every request it still has open and end its
 * Allow-once grants. */
void shim_page_permission_browser_closed(int browser_id) {
  for (int i = 0; i < PP_MAX; i++) {
    pending_t* p = &g_pending[i];
    if (p->callback == NULL || p->target.browser_id != browser_id) continue;
    int handle = p->target.handle;
    unsigned long long request_id = p->id;
    pending_finish(p, p->target.media ? 2 : 3, PP_CAUSE_BROWSER_CLOSED, PP_MODE_LEAVE);
    goCefPagePermissionWithdrawn(handle, request_id, 2);
  }
  shim_pp_once_end(browser_id, PP_CAUSE_BROWSER_CLOSED);
}
