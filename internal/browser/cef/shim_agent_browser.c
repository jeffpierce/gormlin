//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_slot_state.h"
#include "shim_fetch.h"

/* Headless agent browsing on the windowless browsers of shim_fetch_browser.c
 * (slot->context_kind == SHIM_CONTEXT_AGENT). There is no view, window or
 * owner overlay for these, so input goes straight to the CEF host and the page
 * pixels come from the last on_paint frame. Every function runs on the CEF UI
 * thread (the same thread that paints), so the frame needs no lock. */

static shim_slot_t* agent_slot(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL || slot->retiring || slot->context_kind != SHIM_CONTEXT_AGENT) return NULL;
  return slot;
}

/* Returns an add-ref'd host (release with host->base.release), or NULL. */
static cef_browser_host_t* agent_host(int handle) {
  cef_browser_t* br;
  if (agent_slot(handle) == NULL) return NULL;
  br = shim_table_get(handle);
  return br == NULL ? NULL : br->get_host(br);
}

void shim_agent_store_frame(int handle, const void* bgra, int width, int height) {
  shim_slot_t* slot = agent_slot(handle);
  size_t need;
  if (slot == NULL || bgra == NULL || width <= 0 || height <= 0) return;
  need = (size_t)width * (size_t)height * 4u;
  if (slot->agent_frame == NULL || slot->agent_frame_w != width || slot->agent_frame_h != height) {
    free(slot->agent_frame);
    slot->agent_frame = (unsigned char*)malloc(need);
    slot->agent_frame_w = slot->agent_frame_h = 0;
    if (slot->agent_frame == NULL) return;
  }
  memcpy(slot->agent_frame, bgra, need);
  slot->agent_frame_w = width;
  slot->agent_frame_h = height;
  slot->agent_frame_seq++;
}

int shim_agent_frame_info(int handle, int* width, int* height, unsigned long long* seq) {
  shim_slot_t* slot = agent_slot(handle);
  if (slot == NULL || slot->agent_frame == NULL || slot->agent_frame_w == 0) return 0;
  *width = slot->agent_frame_w;
  *height = slot->agent_frame_h;
  *seq = slot->agent_frame_seq;
  return 1;
}

int shim_agent_frame_copy(int handle, unsigned char* dst, int capacity) {
  shim_slot_t* slot = agent_slot(handle);
  size_t need;
  if (slot == NULL || slot->agent_frame == NULL || slot->agent_frame_w == 0) return 0;
  need = (size_t)slot->agent_frame_w * (size_t)slot->agent_frame_h * 4u;
  if ((size_t)capacity < need) return 0;
  memcpy(dst, slot->agent_frame, need);
  return 1;
}

int shim_agent_invalidate(int handle) {
  cef_browser_host_t* h = agent_host(handle);
  if (h == NULL) return 0;
  h->invalidate(h, PET_VIEW);
  h->base.release(&h->base);
  return 1;
}

int shim_agent_mouse_move(int handle, int x, int y) {
  cef_browser_host_t* h = agent_host(handle);
  cef_mouse_event_t m;
  if (h == NULL) return 0;
  memset(&m, 0, sizeof(m));
  m.x = x;
  m.y = y;
  h->send_mouse_move_event(h, &m, 0);
  h->base.release(&h->base);
  return 1;
}

/* Focus, then a left press and release at (x, y): the page's click and the
 * focus its next key events need. */
int shim_agent_mouse_click(int handle, int x, int y) {
  cef_browser_host_t* h = agent_host(handle);
  cef_mouse_event_t m;
  if (h == NULL) return 0;
  memset(&m, 0, sizeof(m));
  m.x = x;
  m.y = y;
  h->set_focus(h, 1);
  h->send_mouse_click_event(h, &m, MBT_LEFT, 0, 1);
  h->send_mouse_click_event(h, &m, MBT_LEFT, 1, 1);
  h->base.release(&h->base);
  return 1;
}

int shim_agent_mouse_wheel(int handle, int x, int y, int dx, int dy) {
  cef_browser_host_t* h = agent_host(handle);
  cef_mouse_event_t m;
  if (h == NULL) return 0;
  memset(&m, 0, sizeof(m));
  m.x = x;
  m.y = y;
  h->send_mouse_wheel_event(h, &m, dx, dy);
  h->base.release(&h->base);
  return 1;
}

int shim_agent_key(int handle, int type, int windows_key_code, int modifiers,
                   unsigned short character) {
  cef_browser_host_t* h = agent_host(handle);
  cef_key_event_t e;
  if (h == NULL) return 0;
  memset(&e, 0, sizeof(e));
  e.size = sizeof(e);
  e.type = (cef_key_event_type_t)type;
  e.windows_key_code = windows_key_code;
  e.modifiers = (uint32_t)modifiers;
  e.character = character;
  e.unmodified_character = character;
  h->send_key_event(h, &e);
  h->base.release(&h->base);
  return 1;
}
