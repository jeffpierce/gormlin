//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"

#define BRANDING_PENDING_CONTEXTS 128

typedef struct {
  int used, browser_id;
  cef_browser_t* browser;
  cef_frame_t* frame;
  cef_v8context_t* context;
} branding_pending_t;

static branding_pending_t g_pending[BRANDING_PENDING_CONTEXTS];

static int pending_same_context(cef_v8context_t* stored,
                                cef_v8context_t* candidate) {
  if (stored == NULL || candidate == NULL || stored->is_same == NULL) return 0;
  candidate->base.add_ref(&candidate->base); /* is_same takes this reference */
  return stored->is_same(stored, candidate);
}

static void pending_release(branding_pending_t* p) {
  if (p->context != NULL) p->context->base.release(&p->context->base);
  if (p->frame != NULL) p->frame->base.release(&p->frame->base);
  if (p->browser != NULL) p->browser->base.release(&p->browser->base);
  memset(p, 0, sizeof(*p));
}

int shim_branding_context_pending(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  int id, free_slot = -1;
  if (browser == NULL || frame == NULL || context == NULL) return 0;
  id = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  if (id <= 0) return 0;
  for (int i = 0; i < BRANDING_PENDING_CONTEXTS; i++) {
    if (!g_pending[i].used) {
      if (free_slot < 0) free_slot = i;
      continue;
    }
    if (g_pending[i].browser_id == id &&
        pending_same_context(g_pending[i].context, context)) return 1;
  }
  if (free_slot < 0) return 0;
  branding_pending_t* p = &g_pending[free_slot];
  p->used = 1; p->browser_id = id; p->browser = browser;
  p->frame = frame; p->context = context;
  browser->base.add_ref(&browser->base);
  frame->base.add_ref(&frame->base);
  context->base.add_ref(&context->base);
  return 1;
}

void shim_branding_context_policy_updated(int browser_id) {
  for (int i = 0; i < BRANDING_PENDING_CONTEXTS; i++) {
    branding_pending_t pending = g_pending[i];
    if (!pending.used || pending.browser_id != browser_id) continue;
    memset(&g_pending[i], 0, sizeof(g_pending[i]));
    shim_branding_render_created(pending.browser, pending.frame,
                                 pending.context);
    pending_release(&pending);
  }
}

void shim_branding_context_released(cef_browser_t* browser,
                                   cef_v8context_t* context) {
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  if (context == NULL) return;
  for (int i = 0; i < BRANDING_PENDING_CONTEXTS; i++) {
    branding_pending_t* p = &g_pending[i];
    if (!p->used || p->browser_id != id ||
        !pending_same_context(p->context, context)) continue;
    pending_release(p);
  }
}

void shim_branding_context_retire(int browser_id) {
  for (int i = 0; i < BRANDING_PENDING_CONTEXTS; i++)
    if (g_pending[i].used && g_pending[i].browser_id == browser_id)
      pending_release(&g_pending[i]);
}
