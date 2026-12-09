//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"
#include <string.h>

extern int goCefBrandFullOverride(void);
extern void goCefBrandOutcome(int browser_id, int capture_only,
                              const char* cause);

void shim_branding_frame_policy(cef_browser_t* browser, cef_frame_t* frame) {
  const char* suffix = strstr(shim_branding_user_agent, " Gormlin/");
  unsigned short wide[128];
  cef_process_message_t* message = NULL;
  cef_list_value_t* list = NULL;
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int handle = id > 0 ? shim_table_find_by_browser_id(id) : 0;
  shim_slot_t* slot = shim_slot_get(handle);
  int enabled = !goCefBrandFullOverride() && suffix != NULL;
  int length = enabled ? (int)strlen(suffix) : 0;
  int i;
  if (slot == NULL || !shim_kind_is_page(slot->context_kind)) goto done;
  if (frame == NULL || frame->send_process_message == NULL) {
    goCefBrandOutcome(id, 0, "renderer_frame_policy_unavailable");
    goto done;
  }
  if (length >= (int)(sizeof(wide) / sizeof(wide[0]))) {
    goCefBrandOutcome(id, 0, "renderer_brand_suffix_too_long");
    goto done;
  }
  for (i = 0; i < length; i++) wide[i] = (unsigned short)(unsigned char)suffix[i];
  message = shim_read_message("gormlin.brand.policy.v1", 2);
  if (message == NULL || message->get_argument_list == NULL) {
    goCefBrandOutcome(id, 0, "renderer_frame_policy_message_unavailable");
    goto done;
  }
  list = message->get_argument_list(message);
  if (list == NULL || !list->set_int(list, 0, enabled) ||
      !shim_read_set_text(list, 1, wide, length)) {
    goCefBrandOutcome(id, 0, "renderer_frame_policy_message_invalid");
    goto done;
  }
  list->base.release(&list->base);
  list = NULL;
  frame->send_process_message(frame, PID_RENDERER, message);
  message = NULL;
done:
  if (list != NULL) list->base.release(&list->base);
  if (message != NULL) message->base.release(&message->base);
}

void CEF_CALLBACK shim_branding_frame_attached(cef_frame_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, int reattached) {
  (void)self;
  (void)reattached;
  shim_branding_frame_policy(browser, frame);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}
