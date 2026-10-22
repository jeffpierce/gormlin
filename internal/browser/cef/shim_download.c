//go:build windows || darwin || linux

/* User-initiated downloads use CEF's native Save As dialog. Observations
 * deliberately omit URL, suggested name and filesystem path. */
#include "shim_internal.h"
#include "shim_download.h"

enum {
  SHIM_DOWNLOAD_AWAITING_SAVE = 0,
  SHIM_DOWNLOAD_IN_PROGRESS = 1,
  SHIM_DOWNLOAD_COMPLETE = 2,
  SHIM_DOWNLOAD_CANCELLED = 3,
  SHIM_DOWNLOAD_INTERRUPTED = 4
};

static void report_download(cef_browser_t* browser,
                            cef_download_item_t* item, int state) {
  if (browser == NULL || item == NULL || item->is_valid == NULL ||
      !item->is_valid(item))
    return;
  int reason = 0;
  if (state == SHIM_DOWNLOAD_INTERRUPTED && item->get_interrupt_reason != NULL)
    reason = (int)item->get_interrupt_reason(item);
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (handle == 0) return;
  goCefDownloadEvent(handle,
      item->get_id != NULL ? item->get_id(item) : 0,
      item->get_received_bytes != NULL ? item->get_received_bytes(item) : 0,
      item->get_total_bytes != NULL ? item->get_total_bytes(item) : -1,
      state, reason);
}

static int CEF_CALLBACK can_download(cef_download_handler_t* self,
                                     cef_browser_t* browser,
                                     const cef_string_t* url,
                                     const cef_string_t* method) {
  (void)self;
  (void)browser;
  (void)url;
  (void)method;
  /* CEF invokes this hook for a user-initiated download action. */
  return 1;
}

static int CEF_CALLBACK on_before_download(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, const cef_string_t* suggested_name,
    cef_before_download_callback_t* callback) {
  (void)self;
  (void)suggested_name;
  if (callback == NULL || callback->cont == NULL) return 0;
  report_download(browser, item, SHIM_DOWNLOAD_AWAITING_SAVE);
  cef_string_t empty_path = {0};
  /* Synchronous continuation needs no retained callback reference. */
  callback->cont(callback, &empty_path, 1);
  return 1;
}

static void CEF_CALLBACK on_download_updated(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, cef_download_item_callback_t* callback) {
  (void)self;
  (void)callback;
  if (item == NULL || item->is_valid == NULL || !item->is_valid(item)) return;
  int state = SHIM_DOWNLOAD_IN_PROGRESS;
  if (item->is_complete != NULL && item->is_complete(item))
    state = SHIM_DOWNLOAD_COMPLETE;
  else if (item->is_canceled != NULL && item->is_canceled(item))
    state = SHIM_DOWNLOAD_CANCELLED;
  else if (item->is_interrupted != NULL && item->is_interrupted(item))
    state = SHIM_DOWNLOAD_INTERRUPTED;
  report_download(browser, item, state);
}

void shim_download_install(cef_download_handler_t* handler) {
  if (handler == NULL) return;
  handler->can_download = can_download;
  handler->on_before_download = on_before_download;
  handler->on_download_updated = on_download_updated;
}
