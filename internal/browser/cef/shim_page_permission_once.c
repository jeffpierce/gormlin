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
    g_once[i].target = *t;
    return 1;
  }
  return 0;
}

/* A rule set for (origin, type) supersedes the held grant for that type. */
void shim_pp_once_forget(const unsigned short* origin, int origin_len,
                         cef_content_setting_types_t type) {
  cef_content_setting_types_t kind;
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    pp_target_t* t = &g_once[i].target;
    if (!g_once[i].used ||
        !shim_pp_origin_equal(t->origin, t->origin_len, origin, origin_len))
      continue;
    for (int bit = 0; bit < 32; bit++)
      if ((t->requested & (1u << bit)) != 0 &&
          shim_pp_kind(t->media, bit, &kind, NULL) && kind == type)
        t->requested &= ~(1u << bit);
    if (t->requested == 0) memset(&g_once[i], 0, sizeof(g_once[i]));
  }
}

void shim_pp_once_end(int browser_id, int cause) {
  for (int i = 0; i < PP_ONCE_MAX; i++) {
    if (!g_once[i].used || g_once[i].target.browser_id != browser_id) continue;
    once_t done = g_once[i];
    memset(&g_once[i], 0, sizeof(g_once[i]));
    shim_pp_settle(&done.target, done.request_id, cause, PP_MODE_DEFAULT);
  }
}

void shim_page_permission_navigation(int browser_id) {
  shim_pp_once_end(browser_id, PP_CAUSE_NAVIGATED);
}
