//go:build darwin

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>
#include "shim_presentation_mac.h"

int shim_mac_content_do_close(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r) return 0;
  r->closing = 1;
  r->visible = 0;
  r->owner_active = 0;
  [(NSView*)r->container setHidden:YES];
  shim_mac_cursor_remove(r);
  if (r->detach_scheduled) return 1;
  r->detach_scheduled = 1;
  uint64_t incarnation = r->incarnation;
  int browser_id = r->browser_id;
  /* CEF native default would performClose: on the shared shell NSWindow.
   * Returning 1 handles close ourselves. Never detach within DoClose: CEF
   * still has its destruction callback stack alive until this returns. */
  dispatch_async(dispatch_get_main_queue(), ^{
    @autoreleasepool {
      shim_mac_content_t* live = shim_mac_content_get(handle);
      if (!live || live->incarnation != incarnation || live->browser_id != browser_id)
        return;
      live->detach_scheduled = 0;
      NSView* page = [(NSView*)live->page retain];
      NSLog(@"[gormlin browser] content_detach handle=%d browser_id=%d incarnation=%llu page_present=%d class=%@ parent_matches=%d",
            handle, browser_id, (unsigned long long)incarnation, page != nil,
            page ? NSStringFromClass([page class]) : @"none",
            page && [page superview] == (NSView*)live->container);
      /* Keep the borrowed identity until its lifetime observer sees actual
       * destruction. Clearing it at dispatch made a failed close unretryable.
       * Retain only across removal, then release inside this explicit pool.
       * Do not touch page/live after release; callbacks may retire the slot. */
      [page removeFromSuperview];
      live->detach_completed = 1;
      [page release];
    }
    NSLog(@"[gormlin browser] content_detach_pool_drained handle=%d browser_id=%d incarnation=%llu still_registered=%d",
          handle, browser_id, (unsigned long long)incarnation,
          shim_mac_content_get(handle) != NULL);
    /* DoClose returned 1 to keep CEF from closing the shared shell window.
     * Resume this browser close after detaching its embedded native view. */
    shim_mac_content_resume_close(handle, browser_id, incarnation);
  });
  return 1;
}

void shim_mac_content_resume_close(int handle, int browser_id,
                                   uint64_t incarnation) {
  shim_mac_content_t* live = shim_mac_content_get(handle);
  if (!live || live->browser_id != browser_id ||
      live->incarnation != incarnation || !live->detach_completed)
    return;
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
  if (!host) return;
  NSLog(@"[gormlin browser] content_close_resumed handle=%d browser_id=%d incarnation=%llu",
        handle, browser_id, (unsigned long long)incarnation);
  host->close_browser(host, 1);
  host->base.release(&host->base);
}
void shim_mac_content_before_close(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r) return;
  NSLog(@"[gormlin browser] content_closed handle=%d browser_id=%d incarnation=%llu",
        handle, r->browser_id, (unsigned long long)r->incarnation);
  shim_mac_content_forget(handle);
}

void shim_mac_content_close_all(void) {
  for (int h = shim_table_next(0); h; h = shim_table_next(h)) {
    shim_mac_content_t* r = shim_mac_content_get(h);
    if (!r || r->closing) continue;
    cef_browser_t* browser = shim_table_get(h);
    cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
    if (!host) continue;
    host->close_browser(host, 1);
    host->base.release(&host->base);
  }
}
