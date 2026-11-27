//go:build windows || darwin || linux

#include "shim_views_private.h"

void shim_views_after_created(cef_browser_t* browser) {
  /* BrowserViewDelegate owns handle correlation before slot->view is set. */
  shim_page_canvas_apply(browser, NULL);
}

void shim_views_before_close(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot) return;
  cef_browser_view_t* view = slot->view;
  cef_overlay_controller_t* overlay = slot->overlay;
  slot->view = NULL;
  slot->overlay = NULL;
  if (overlay != NULL) {
    if (overlay->is_valid(overlay)) overlay->destroy(overlay);
    overlay->base.release(&overlay->base);
  }
  if (view != NULL) view->base.base.release(&view->base.base);
  if (handle == g_shell_handle) {
    g_shell_handle = 0;
    if (g_window != NULL) g_window->close(g_window);
  }
}
