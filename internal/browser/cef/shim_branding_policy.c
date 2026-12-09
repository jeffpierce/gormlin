//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"

#define BRANDING_PAGE_SLOTS 128

extern void goCefBrandOutcome(int browser_id, int capture_only,
                              const char* cause);

static int g_branding_page_browsers[BRANDING_PAGE_SLOTS];

static int branding_page_set(int browser_id, int enabled) {
  int i, free_slot = -1;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++) {
    if (g_branding_page_browsers[i] == browser_id) {
      if (!enabled) g_branding_page_browsers[i] = 0;
      return 1;
    }
    if (free_slot < 0 && g_branding_page_browsers[i] == 0) free_slot = i;
  }
  if (!enabled) return 1;
  if (free_slot < 0) return 0;
  g_branding_page_browsers[free_slot] = browser_id;
  return 1;
}

static int branding_page_has(int browser_id) {
  int i;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++)
    if (g_branding_page_browsers[i] == browser_id) return 1;
  return 0;
}

int shim_branding_page_allowed(cef_browser_t* browser) {
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  return branding_page_has(id);
}

void CEF_CALLBACK shim_branding_frame_attached(cef_frame_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, int reattached) {
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int handle = id > 0 ? shim_table_find_by_browser_id(id) : 0;
  shim_slot_t* slot = shim_slot_get(handle);
  cef_process_message_t* message = NULL;
  (void)self;
  (void)reattached;
  if (slot != NULL && shim_kind_is_page(slot->context_kind)) {
    if (frame == NULL || frame->send_process_message == NULL) {
      goCefBrandOutcome(id, 0, "renderer_frame_policy_unavailable");
      goto done;
    }
    message = shim_read_message("gormlin.brand.policy.v1", 0);
    if (message == NULL) {
      goCefBrandOutcome(id, 0, "renderer_frame_policy_message_unavailable");
      goto done;
    }
    frame->send_process_message(frame, PID_RENDERER, message);
    message = NULL;
  }
done:
  if (message != NULL) message->base.release(&message->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

int shim_branding_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  int id;
  (void)frame;
  if (source != PID_BROWSER || browser == NULL || message == NULL ||
      !shim_read_name_is(message, "gormlin.brand.policy.v1")) return 0;
  id = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  if (id <= 0) return 1;
  if (!branding_page_set(id, 1))
    goCefBrandOutcome(id, 0, "renderer_page_policy_table_full");
  return 1;
}

void shim_branding_render_retire(int browser_id) {
  branding_page_set(browser_id, 0);
}
