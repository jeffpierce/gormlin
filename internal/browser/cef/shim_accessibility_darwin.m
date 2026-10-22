//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_presentation_mac.h"

static int accessibility_enabled;

void shim_mac_accessibility_apply(cef_browser_t* browser) {
  if (!accessibility_enabled || !browser || ![NSThread isMainThread]) return;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return;
  host->set_accessibility_state(host, STATE_ENABLED);
  host->base.release(&host->base);
}

void shim_mac_accessibility_enable(const char* source) {
  if (![NSThread isMainThread]) return;
  int first = !accessibility_enabled;
  accessibility_enabled = 1;
  int count = 0;
  for (int h = shim_table_next(0); h; h = shim_table_next(h)) {
    cef_browser_t* browser = shim_table_get(h);
    if (!browser) continue;
    shim_mac_accessibility_apply(browser); ++count;
  }
  if (first)
    NSLog(@"[gormlin shell] accessibility_enabled source=%s browsers=%d", source, count);
}
