//go:build windows || darwin || linux

#include "shim_internal.h"

/* Allow-once: Chromium keeps its ALLOW while the document lives (pages check it
 * at use); the next main-frame navigation or close resets it. UI thread only. */

#define PP_ONCE_MAX 64

typedef struct {
  int used;
  unsigned long long request_id;
  pp_target_t target;
} once_t;

static once_t g_once[PP_ONCE_MAX];

int shim_pp_once_add(const pp_target_t* t, unsigned long long request_id) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    if (g_once[i].used) continue;
    g_once[i].used = 1;
    g_once[i].request_id = request_id;
    shim_pp_target_retain(&g_once[i].target, t);
    return 1;
  }
  return 0;
}

/* A rule set for (origin, type) supersedes the held grant for that type. */
void shim_pp_once_forget(cef_request_context_t* context, const unsigned short* origin, int origin_len,
                         cef_content_setting_types_t type) {
  cef_content_setting_types_t kind;
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    pp_target_t* t = &g_once[i].target;
    if (!g_once[i].used || !shim_pp_context_equal(t->context, context) ||
        !shim_pp_origin_equal(t->origin, t->origin_len, origin, origin_len))
      continue;
    int removed = 0;
    for (int bit = 0; bit < 32; bit++)
      if ((t->requested & (1u << bit)) != 0 &&
          shim_pp_kind(t->media, bit, &kind, NULL) && kind == type) {
        t->requested &= ~(1u << bit);
        removed = 1;
      }
    if (!removed) continue;
    pp_target_t reset;
    shim_pp_target_retain(&reset, t);
    if (t->requested == 0) {
      once_t done = g_once[i];
      memset(&g_once[i], 0, sizeof(g_once[i]));
      shim_pp_target_release(&done.target);
    }
    // Forget the old native coordinate as well as its owner. It may have a
    // different embedding top origin from the new rule/request's coordinate.
    for(int bit=0;bit<32;bit++) {
      cef_content_setting_types_t reset_type;
      if(shim_pp_kind(reset.media,bit,&reset_type,NULL) && reset_type==type) {
        reset.requested|=1u<<bit;
        shim_pp_apply_one(reset.context, reset.origin, reset.origin_len,
            reset.top, reset.top_len, type, shim_pp_policy_mode(&reset,0,bit,type));
        break;
      }
    }
    shim_pp_target_release(&reset);
  }
}

void shim_pp_once_end(int browser_id, int cause) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    if (!g_once[i].used || g_once[i].target.browser_id != browser_id) continue;
    once_t done = g_once[i];
    memset(&g_once[i], 0, sizeof(g_once[i]));
    shim_pp_settle(&done.target, done.request_id, cause, PP_MODE_DEFAULT);
    shim_pp_target_release(&done.target);
  }
}

void shim_page_permission_navigation(int browser_id) {
  shim_page_permission_revoke_browser(browser_id, PP_CAUSE_NAVIGATED);
}

int shim_pp_once_has_request(unsigned long long request_id) {
  for (int i = 0; i < PP_ONCE_MAX; i++)
    if (g_once[i].used && g_once[i].request_id == request_id) return 1;
  return 0;
}

int shim_pp_once_holds(const pp_target_t* target, cef_content_setting_types_t type) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    pp_target_t* t = &g_once[i].target;
    if (!g_once[i].used || !shim_pp_context_equal(t->context, target->context) ||
        !shim_pp_origin_equal(t->origin, t->origin_len, target->origin, target->origin_len) ||
        !shim_pp_origin_equal(t->top, t->top_len, target->top, target->top_len)) continue;
    for (int bit = 0; bit < 32; bit++) {
      cef_content_setting_types_t kind;
      if ((t->requested & (1u << bit)) && shim_pp_kind(t->media, bit, &kind, NULL) && kind == type) return 1;
    }
  }
  return 0;
}

void shim_pp_once_profile_end(uint64_t epoch, uint64_t profile, int cause) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    if (!g_once[i].used || g_once[i].target.epoch != epoch || g_once[i].target.profile != profile) continue;
    once_t done = g_once[i];
    memset(&g_once[i], 0, sizeof(g_once[i]));
    shim_pp_settle(&done.target, done.request_id, cause, PP_MODE_DEFAULT);
    shim_pp_target_release(&done.target);
  }
}

void shim_pp_once_shutdown(void) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    if (!g_once[i].used) continue;
    once_t done = g_once[i];
    memset(&g_once[i], 0, sizeof(g_once[i]));
    shim_pp_settle(&done.target, done.request_id, PP_CAUSE_SHUTDOWN, PP_MODE_DEFAULT);
    shim_pp_target_release(&done.target);
  }
}
