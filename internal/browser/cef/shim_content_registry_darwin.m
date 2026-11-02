//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_mac_page_window.h"

static uint64_t next_incarnation;

shim_mac_content_t* shim_mac_content_get(int handle) {
  if (![NSThread isMainThread]) return NULL;
  shim_slot_t* slot = shim_slot_get(handle);
  shim_mac_content_t* r = slot ? slot->mac_content : NULL;
  if (!r || r->handle != handle) return NULL;
  if (r->browser_id > 0 && slot->browser_id != r->browser_id)
    return NULL;
  return r;
}

shim_mac_content_t* shim_mac_content_reserve(int handle) {
  if (![NSThread isMainThread]) return NULL;
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->mac_content) return NULL;
  shim_mac_content_t* r = calloc(1, sizeof(*r));
  if (!r) { shim_creation_fail("mac_content_state_allocation_failed"); return NULL; }
  slot->mac_content = r;
  r->handle = handle;
  r->browser_id = -1;
  r->incarnation = ++next_incarnation;
  r->zoom = r->backing_scale = 1;
  r->geometry_pending = 1;
  r->failure = "awaiting_stage_measurement";
  return r;
}

int shim_mac_content_is_handle(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  return slot && !slot->retiring && shim_mac_content_get(handle) != NULL;
}

void shim_mac_content_forget(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (r == NULL) return;
  shim_mac_cursor_remove(r);
  /* The page window outlives the record until on_window_destroyed; it must
   * not stay attached to the shell or ordered in. */
  shim_mac_page_detach(r, "detach_forget");
  r->container = r->page = r->window = NULL;
  r->pw = NULL;
  free(r->holes);
  free(r->label);
  shim_slot_get(handle)->mac_content = NULL;
  free(r);
}

int shim_mac_content_visible(void) {
  for (int h = shim_table_next(0); h; h = shim_table_next(h)) {
    shim_mac_content_t* r = shim_mac_content_get(h);
    if (r && !r->closing && r->visible) return r->handle;
  }
  return 0;
}

int shim_mac_content_focused(void) {
  NSResponder* responder = [[NSApp keyWindow] firstResponder];
  if (![responder isKindOfClass:[NSView class]]) return 0;
  for (int h = shim_table_next(0); h; h = shim_table_next(h)) {
    shim_mac_content_t* r = shim_mac_content_get(h);
    if (r && r->page && [(NSView*)responder isDescendantOf:(NSView*)r->page])
      return r->handle;
  }
  return 0;
}
