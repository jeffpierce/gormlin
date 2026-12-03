//go:build windows || darwin || linux

#include "shim_views_private.h"
#if defined(_WIN32)
#include "shim_caption_windows.h"
#endif
#if defined(__APPLE__)
#include "shim_presentation_mac.h"
/* Each drag callback owns the browser, frame and data references CEF hands it
 * (drag_handler cpptoc) and releases them once (gormlin_bugs:591). */
static int CEF_CALLBACK drag_enter(cef_drag_handler_t* self, cef_browser_t* browser,
    cef_drag_data_t* data, cef_drag_operations_mask_t mask) {
  (void)self; (void)mask;
  if (data) data->base.release(&data->base);
  if (!browser) return 0;
  int h = shim_table_find_by_browser_id(browser->get_identifier(browser));
  browser->base.release(&browser->base);
  shim_mac_content_t* r = shim_mac_content_get(h);
  return r && r->owner_active; /* Native human drag/drop is unchanged otherwise. */
}
#endif

static cef_drag_handler_t* g_drag_handler;

static void regions_changed(cef_browser_t* browser, cef_frame_t* frame,
    size_t count, const cef_draggable_region_t* regions) {
  int handle;
  if (g_window == NULL || browser == NULL || frame == NULL ||
      frame->is_main == NULL || !frame->is_main(frame)) return;
  handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (handle == 0 || handle != g_shell_handle) return;
  if (count > 256) {
#if defined(_WIN32)
    shim_caption_regions_rejected(handle, browser->get_identifier(browser), count);
#endif
    return;
  }
#if defined(_WIN32)
  shim_slot_t* slot = shim_slot_get(handle);
  cef_rect_t view_bounds = {0};
  if (slot && slot->view) view_bounds = slot->view->base.get_bounds(&slot->view->base);
  cef_window_t* expected_window = g_window;
#endif
  g_window->set_draggable_regions(g_window, count, regions);
#if defined(_WIN32)
  shim_caption_regions(handle, browser->get_identifier(browser), count, regions,
      &view_bounds, g_window == expected_window);
#endif
}

/* CEF hands this callback its own browser and frame references (drag_handler
 * cpptoc); both are released once, after every exit of regions_changed
 * (gormlin_bugs:591). */
static void CEF_CALLBACK draggable_regions(
    cef_drag_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    size_t count, const cef_draggable_region_t* regions) {
  (void)self;
  regions_changed(browser, frame, count, regions);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

static cef_drag_handler_t* CEF_CALLBACK get_drag_handler(cef_client_t* self) {
  (void)self;
  if (g_drag_handler == NULL) return NULL;
  g_drag_handler->base.add_ref(&g_drag_handler->base);
  return g_drag_handler;
}

void shim_views_install_drag_handler(cef_client_t* client) {
  if (client == NULL) return;
  if (g_drag_handler == NULL) {
    g_drag_handler = (cef_drag_handler_t*)shim_rc_new(sizeof(*g_drag_handler));
    if (g_drag_handler == NULL) return;
    g_drag_handler->on_draggable_regions_changed = draggable_regions;
#if defined(__APPLE__)
    g_drag_handler->on_drag_enter = drag_enter;
#endif
  }
  client->get_drag_handler = get_drag_handler;
}
