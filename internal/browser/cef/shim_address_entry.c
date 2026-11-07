//go:build windows || darwin || linux

#include "shim_internal.h"

/* Reports whether the browser's visible navigation entry was reached with post
 * data. Runs on the UI thread from the display handler, where CEF allows the
 * read. A page reached by POST cannot be reproduced by a GET, so Go never
 * records its address for replay. */
int shim_address_entry_has_post_data(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  if (host == NULL) return 0;
  cef_navigation_entry_t* entry = host->get_visible_navigation_entry(host);
  int post = 0;
  if (entry != NULL) {
    post = entry->has_post_data(entry) ? 1 : 0;
    entry->base.release(&entry->base);
  }
  host->base.release(&host->base);
  return post;
}
