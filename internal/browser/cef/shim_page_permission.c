//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_permission_handler_capi.h"
#include "shim_page_permission_store.h"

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
 * Policy answers are followed by current-owner shadow reconciliation;
 * cancel-only disposition does not acquire claims or restore grants.
 * Chromium's setting is an effect, never another permission rule owner.
 */

extern int goCefPagePermissionRequest(int handle, unsigned long long request_id,
    int popup_id, int media, unsigned int requested,
    const unsigned short* origin, int origin_len, int embargo,
    unsigned long long epoch, unsigned long long browser_key,
    unsigned long long profile, int kind);
extern void goCefPagePermissionTerminal(unsigned long long,unsigned long long,
    unsigned long long,int,int,unsigned long long,int);
extern void goCefPagePermissionIngressCancelled(unsigned long long,unsigned long long,int);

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
static int pending_finish(pending_t* p, int decision, int cause, int mode) {
  pending_t done = *p;
  int outcome = 1;
  memset(p, 0, sizeof(*p));
  if (mode == PP_MODE_ONCE && !shim_pp_once_add(&done.target, done.id)) {
    decision = 2; mode = PP_MODE_DEFAULT; cause = PP_CAUSE_ONCE_TABLE_FULL;
    outcome = -2;
  }
  /* Establish irreversible callback ownership BEFORE any reentrant CEF
   * effect. Go enrolled this bounded owner before acknowledging ingress. */
  goCefPagePermissionTerminal(done.target.epoch,done.target.browser_key,
      done.target.profile,done.target.kind,done.target.handle,done.id,cause);
  if (mode == PP_MODE_ALLOW || mode == PP_MODE_BLOCK) {
    for (int bit = 0; bit < 32; bit++) {
      cef_content_setting_types_t type;
      if ((done.target.requested & (1u << bit)) && shim_pp_kind(done.target.media, bit, &type, NULL))
        shim_pp_once_forget(done.target.context, done.target.origin, done.target.origin_len, type);
    }
  }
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
  // cont() may synchronously navigate/close and revoke the pre-reserved once
  // owner. Do not install or preserve a new grant after that retirement.
  if (mode == PP_MODE_ONCE && !shim_pp_once_has_request(done.id)) mode = PP_MODE_DEFAULT;
  /* A close-safe cancellation consumes only this callback. It must not
   * restore ALLOW or acquire a new policy claim while the host is closing. */
  if(cause!=PP_CAUSE_CANCELLED && !shim_pp_settle(&done.target, done.id, cause, mode) && outcome==1)outcome=-5;
  shim_pp_target_release(&done.target);
  return outcome;
}

int shim_page_permission_request(cef_browser_t* browser, int handle,
    int popup, int media, uint64_t prompt_id, const cef_string_t* origin,
    uint32_t requested, void* callback) {
  pending_t* p = NULL;
  for (int i = 0; i < PP_MAX; i++)
    if (g_pending[i].callback == NULL) { p = &g_pending[i]; break; }
  if (p == NULL || callback == NULL) return 0;
  if (!shim_lifecycle_admits_creation()) return -2;
  p->id = g_next_id++;
  p->prompt_id = prompt_id;
  p->callback = callback;
  if (!shim_pp_target_fill(&p->target, browser, handle, media, requested, origin)) {
    shim_pp_target_release(&p->target);
    memset(p, 0, sizeof(*p));
    return -1; // caller still owns the callback and performs its refusal
  }
  /* Embargo counts left by earlier dismissals cannot outlive this request. */
  int embargo = shim_pp_embargo_clear(p->target.context, p->target.origin, p->target.origin_len);
  unsigned long long id=p->id;
  uint64_t epoch=p->target.epoch;
  int accepted=goCefPagePermissionRequest(handle, id, popup ? p->target.browser_id : 0, media, (unsigned int)requested,
      origin != NULL ? (const unsigned short*)origin->str : NULL,
      origin != NULL ? (int)origin->length : 0, embargo,
      p->target.epoch, p->target.browser_key, p->target.profile, p->target.kind);
  if(!accepted) {
    /* The caller transferred callback ownership to us. Clear before cancel
     * (which may reenter), consume once and return handled, never fall through
     * to the caller's second refusal/release path. No rule/ALLOW is written. */
    pending_t* held=pending_by_id(id);
    int result=held?pending_finish(held,3,PP_CAUSE_CANCELLED,PP_MODE_LEAVE):0;
    goCefPagePermissionIngressCancelled(epoch,id,result);
  }
  return 1;
}

int shim_page_permission_respond(unsigned long long request_id, int decision, int mode) {
  pending_t* p = pending_by_id(request_id);
  if (p == NULL) return 0;
  pp_policy_t policy;
  shim_pp_policy_read(&p->target,request_id,&policy);
  uint64_t epoch=p->target.epoch,browser=p->target.browser_key,profile=p->target.profile;
  int result=shim_page_permission_respond_current(request_id,decision,mode,
      policy.revision,policy.session_revision);
  /* Compatibility API has no retained effect ticket consumer. The typed
   * production API below retains/reconciles/releases its own exact record. */
  if(result==1 || result==-2 || result==-5)shim_pp_effect_release(epoch,request_id,browser,profile);
  return result;
}

int shim_page_permission_respond_current(unsigned long long request_id, int decision,
    int mode, unsigned long long revision, unsigned long long session_revision) {
  if (mode != PP_MODE_DEFAULT && mode != PP_MODE_ALLOW && mode != PP_MODE_ONCE && mode != PP_MODE_BLOCK) return -1;
  pending_t* p = pending_by_id(request_id);
  if (p == NULL) return 0;
  pp_policy_t policy;
  shim_pp_policy_read(&p->target,request_id,&policy);
  if (!policy.valid) {
    if(decision==1)return -3;
    if(!shim_pp_effect_reserve(&p->target,request_id))return -4;
    return pending_finish(p,decision,PP_CAUSE_ANSWERED,PP_MODE_DEFAULT);
  }
  if (policy.revision!=revision || policy.session_revision!=session_revision) return -3;
  for(int bit=0;bit<32;bit++)
    if ((p->target.requested & (1u<<bit)) &&
        ((decision!=3 && policy.states[bit]==3) || (decision==1 &&
          (policy.states[bit]==2 || (mode==PP_MODE_ALLOW && policy.states[bit]!=1))))) return -3;
  /* Reserve effect coordinates before consuming a callback that may persist
   * an ALLOW. Refusal leaves the same callback/target intact for reevaluation. */
  if(!shim_pp_effect_reserve(&p->target,request_id))return -4;
  if ((decision==1 || decision==2) && !shim_pp_shadow_capture(&p->target)) {
    shim_pp_effect_release(p->target.epoch,request_id,p->target.browser_key,p->target.profile);return -4;
  }
  return pending_finish(p, decision, PP_CAUSE_ANSWERED, mode);
}

int shim_page_permission_cancel(unsigned long long epoch,unsigned long long id,
    unsigned long long browser,unsigned long long profile) {
  pending_t* p=pending_by_id(id);if(!p)return 0;
  if(p->target.epoch!=epoch || p->target.browser_key!=browser || p->target.profile!=profile)return -3;
  return pending_finish(p,3,PP_CAUSE_CANCELLED,PP_MODE_LEAVE);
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
    pending_finish(p, 0, PP_CAUSE_WITHDRAWN, PP_MODE_LEAVE);
    return;
  }
}

/* The browser is closing: cancel every request it still has open and end its
 * Allow-once grants. */
void shim_page_permission_browser_closed(int browser_id) {
  shim_page_permission_revoke_browser(browser_id, PP_CAUSE_BROWSER_CLOSED);
}

void shim_page_permission_revoke_browser(int browser_id, int cause) {
  for (int i = 0; i < PP_MAX; i++) {
    pending_t* p = &g_pending[i];
    if (p->callback == NULL || p->target.browser_id != browser_id) continue;
    pending_finish(p, p->target.media ? 2 : 3, cause, PP_MODE_LEAVE);
  }
  shim_pp_once_end(browser_id, cause);
}

void shim_page_permission_profile_retiring(uint64_t epoch, uint64_t profile) {
  for (int i = 0; i < PP_MAX; i++) {
    pending_t* p = &g_pending[i];
    if (p->callback == NULL || p->target.epoch != epoch || p->target.profile != profile) continue;
    pending_finish(p, p->target.media ? 2 : 3, PP_CAUSE_PROFILE_RETIRED, PP_MODE_LEAVE);
  }
  shim_pp_once_profile_end(epoch, profile, PP_CAUSE_PROFILE_RETIRED);
  shim_pp_effect_end(epoch,profile,0);
  shim_pp_shadow_end(epoch,profile,0);
}

void shim_page_permission_shutdown(void) {
  for (int i = 0; i < PP_MAX; i++) {
    if (g_pending[i].callback == NULL) continue;
    pending_finish(&g_pending[i], g_pending[i].target.media ? 2 : 3, PP_CAUSE_SHUTDOWN, PP_MODE_LEAVE);
  }
  shim_pp_once_shutdown();
  shim_pp_effect_end(shim_lifecycle_epoch,0,1);
  shim_pp_shadow_end(shim_lifecycle_epoch,0,1);
}
