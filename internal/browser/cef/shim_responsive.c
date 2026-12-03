//go:build windows || darwin || linux

#include "shim_internal.h"

/* The engine's own report that a page's renderer stopped answering input, and
 * that it answers again. A stalled renderer shows no caret and applies typed
 * keys late; without these two receipts that is indistinguishable in the log
 * from keys sent to the wrong window. The engine's handling is left as it is
 * (return 0): this only observes. UI thread. */
extern void goCefPageResponsive(int owner, int browser_id, int responsive);

/* CEF hands both callbacks their own browser reference (request_handler
 * cpptoc); the id read here is its last use, so it is released here
 * (gormlin_bugs:591). */
static int owner_of(cef_browser_t* browser, int* bid) {
  int owner;
  *bid = (browser != NULL && browser->get_identifier != NULL)
             ? browser->get_identifier(browser) : -1;
  if (browser != NULL) browser->base.release(&browser->base);
  owner = shim_table_find_by_browser_id(*bid);
  return owner != 0 ? owner : shim_popup_opener_handle(*bid);
}

static int CEF_CALLBACK on_unresponsive(
    cef_request_handler_t* self, cef_browser_t* browser,
    cef_unresponsive_process_callback_t* callback) {
  int bid;
  (void)self;
  /* Unused: the engine's own handling continues (return 0). */
  if (callback != NULL) callback->base.release(&callback->base);
  int owner = owner_of(browser, &bid);
  goCefPageResponsive(owner, bid, 0);
  return 0;
}

static void CEF_CALLBACK on_responsive(cef_request_handler_t* self,
                                       cef_browser_t* browser) {
  int bid;
  (void)self;
  int owner = owner_of(browser, &bid);
  goCefPageResponsive(owner, bid, 1);
}

void shim_responsive_install(cef_request_handler_t* request) {
  if (request == NULL) return;
  request->on_render_process_unresponsive = on_unresponsive;
  request->on_render_process_responsive = on_responsive;
}
