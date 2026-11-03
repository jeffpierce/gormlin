//go:build windows || darwin

#include "shim_internal.h"
#include "include/cef_color_ids.h"

/* CEF makes a Chrome-style page's base transparent (CEF issue 3891), so a page with
 * no CSS background shows its BrowserView's theme color; paint that view white. */

extern void goCefPageCanvas(int handle, int browser_id, int phase, int outcome,
                            unsigned int before, unsigned int theme_primary);

#define CANVAS_COLOR 0xFFFFFFFFu
enum { CANVAS_APPLIED = 1, CANVAS_KEPT = 2, CANVAS_NO_VIEW = 3 };

/* phase 1: the browser was created; 2: a main-frame load started. */
void shim_page_canvas_apply(cef_browser_t* browser, int phase) {
  cef_browser_host_t* host;
  cef_browser_view_t* view;
  cef_runtime_style_t style;
  cef_color_t before, theme;
  int id, handle;
  if (browser == NULL || p_cef_browser_view_get_for_browser == NULL) return;
  host = browser->get_host(browser);
  if (host == NULL) return;
  style = host->get_runtime_style(host);
  host->base.release(&host->base);
  if (style != CEF_RUNTIME_STYLE_CHROME) return; /* the shell and web_fetch are Alloy */
  id = browser->get_identifier(browser);
  handle = shim_table_find_by_browser_id(id);
  browser->base.add_ref(&browser->base); /* the C API consumes the argument's ref */
  view = p_cef_browser_view_get_for_browser(browser);
  if (view == NULL) {
    goCefPageCanvas(handle, id, phase, CANVAS_NO_VIEW, 0, 0);
    return;
  }
  before = view->base.get_background_color(&view->base);
  if (before != CANVAS_COLOR) {
    theme = view->base.get_theme_color(&view->base, CEF_ColorPrimaryBackground);
    view->base.set_background_color(&view->base, CANVAS_COLOR);
    goCefPageCanvas(handle, id, phase, CANVAS_APPLIED, before, theme);
  } else if (phase == 1) {
    goCefPageCanvas(handle, id, phase, CANVAS_KEPT, before, 0);
  }
  view->base.base.release(&view->base.base);
}
