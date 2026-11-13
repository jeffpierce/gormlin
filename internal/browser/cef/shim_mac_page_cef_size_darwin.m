//go:build darwin

#import <AppKit/AppKit.h>
#include <math.h>
#include <stdio.h>
#include "shim_mac_page_window.h"

/* CEF Views keeps its own bounds for the page window and lays the browser view out from them, while the
 * window's frame is set through AppKit (shim_mac_page_window_sync). When CEF's bounds lag that frame, the page
 * stays laid out at its old size inside a resized stage: the project lead's Mac, divider drag, 0.9.1227+4c7e96d0,
 * 2026-11-07, the page kept 956 of 1286 points with a blank strip beside it. This brings CEF's window to the
 * frame (CEF screen coordinates: DIP, top-left origin of the primary screen), then the browser view to the
 * window, and records a receipt whenever either lagged, with the sizes before and after. */
void shim_mac_page_cef_bounds_sync(shim_mac_content_t* r, NSRect frame) {
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)r->pw;
  if (!pw || !pw->window || !pw->view) return;
  cef_view_t* wv = &pw->window->base.base;
  cef_view_t* bv = &pw->view->base;
  NSScreen* primary = [[NSScreen screens] firstObject];
  if (!primary) return;
  cef_rect_t want = {(int)lround(NSMinX(frame)), (int)lround(NSMaxY([primary frame]) - NSMaxY(frame)),
                     (int)lround(NSWidth(frame)), (int)lround(NSHeight(frame))};
  cef_rect_t had = wv->get_bounds_in_screen(wv);
  cef_size_t page = bv->get_size(bv);
  int window_lag = had.x != want.x || had.y != want.y || had.width != want.width || had.height != want.height;
  if (!window_lag && page.width == want.width && page.height == want.height) return;
  if (window_lag) wv->set_bounds(wv, &want);
  cef_size_t laid = bv->get_size(bv);
  if (laid.width != want.width || laid.height != want.height) pw->window->base.layout(&pw->window->base);
  cef_rect_t now = wv->get_bounds_in_screen(wv);
  cef_size_t after = bv->get_size(bv);
  int ok = now.width == want.width && now.height == want.height && after.width == want.width &&
           after.height == want.height && NSEqualRects([(NSWindow*)r->window frame], frame);
  char d[240];
  snprintf(d, sizeof(d), "want=%d,%d,%dx%d cef_window=%d,%d,%dx%d->%d,%d,%dx%d browser_view=%dx%d->%dx%d"
           " appkit_frame_kept=%d", want.x, want.y, want.width, want.height, had.x, had.y, had.width, had.height,
           now.x, now.y, now.width, now.height, page.width, page.height, after.width, after.height,
           NSEqualRects([(NSWindow*)r->window frame], frame) ? 1 : 0);
  shim_mac_page_receipt_record(ok ? "cef_bounds_synced" : "cef_bounds_stale", r, d);
}
