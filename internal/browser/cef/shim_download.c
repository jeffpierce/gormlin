//go:build windows || darwin || linux

/* User-initiated downloads use CEF's native Save As dialog. Observations carry
 * the file name and saved path (the Downloads view lists them and opens or
 * reveals the file) but never the source URL. The Downloads view is the only
 * downloads UI: Chrome's bubble is kept closed by the content-profile
 * preference in shim_profile_prefs.c. Callbacks run on the CEF thread,
 * and shim_download_cancel is only called through Host.Do, which runs there
 * too, so the cancel table needs no lock.
 *
 * Downloads are off in secure tabs (and their popups): can_download refuses
 * before any request is made, and the later hooks refuse or cancel anything
 * that arrives another way, so no byte of it reaches disk or the view. */
#include "shim_internal.h"
#include "shim_download.h"
#include "shim_secure.h"

static void secure_refused(int handle, int stage, cef_download_item_t* item,
                           const cef_string_t* url) {
  cef_string_userfree_t own = NULL;
  if (url == NULL && item != NULL && item->get_url != NULL) url = own = item->get_url(item);
  goCefSecureDownloadRefused(handle, stage, url != NULL ? (unsigned short*)url->str : NULL,
                             url != NULL ? (int)url->length : 0);
  if (own != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)own);
}

enum {
  SHIM_DOWNLOAD_AWAITING_SAVE = 0,
  SHIM_DOWNLOAD_IN_PROGRESS = 1,
  SHIM_DOWNLOAD_COMPLETE = 2,
  SHIM_DOWNLOAD_CANCELLED = 3,
  SHIM_DOWNLOAD_INTERRUPTED = 4
};

enum { SHIM_DOWNLOAD_CANCEL_SLOTS = 64 };
static struct {
  unsigned int id;
  cef_download_item_callback_t* callback;
} g_cancel[SHIM_DOWNLOAD_CANCEL_SLOTS];

static void cancel_forget(unsigned int id) {
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++) {
    if (g_cancel[i].callback != NULL && g_cancel[i].id == id) {
      g_cancel[i].callback->base.release(&g_cancel[i].callback->base);
      g_cancel[i].callback = NULL;
    }
  }
}

/* Keeps the newest callback for an in-progress download. Returns 0 when all
 * slots hold other live downloads; that download then cannot be cancelled
 * from the Downloads view and Go reports it. */
static int cancel_remember(unsigned int id, cef_download_item_callback_t* cb) {
  if (cb == NULL) return 0;
  cancel_forget(id);
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++) {
    if (g_cancel[i].callback == NULL) {
      cb->base.add_ref(&cb->base);
      g_cancel[i].id = id;
      g_cancel[i].callback = cb;
      return 1;
    }
  }
  return 0;
}

/* 1 when a tracked download was asked to cancel (op 0), pause (op 1) or
 * resume (op 2), 0 when none is tracked. */
int shim_download_control(unsigned int id, int op) {
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++) {
    if (g_cancel[i].callback != NULL && g_cancel[i].id == id) {
      cef_download_item_callback_t* cb = g_cancel[i].callback;
      if (op == 0) cb->cancel(cb);
      else if (op == 1) cb->pause(cb);
      else cb->resume(cb);
      return 1;
    }
  }
  return 0;
}

/* fallback_name is the name CEF hands on_before_download. The item has no
 * suggested name until a target is chosen, so a download cancelled at the Save
 * dialog would otherwise be listed without one. */
static void report_download(cef_browser_t* browser,
                            cef_download_item_t* item, int state,
                            int cancellable, const cef_string_t* fallback_name) {
  int paused = state == SHIM_DOWNLOAD_IN_PROGRESS && item != NULL &&
               item->is_paused != NULL && item->is_paused(item);
  if (browser == NULL || item == NULL || item->is_valid == NULL ||
      !item->is_valid(item))
    return;
  int reason = 0;
  if (state == SHIM_DOWNLOAD_INTERRUPTED && item->get_interrupt_reason != NULL)
    reason = (int)item->get_interrupt_reason(item);
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (handle == 0) return;
  static const unsigned short empty[] = {0};
  cef_string_userfree_t name =
      item->get_suggested_file_name != NULL ? item->get_suggested_file_name(item) : NULL;
  cef_string_userfree_t path =
      item->get_full_path != NULL ? item->get_full_path(item) : NULL;
  unsigned short* shown_name = name != NULL ? (unsigned short*)name->str : (unsigned short*)empty;
  int shown_name_len = name != NULL ? (int)name->length : 0;
  if (shown_name_len == 0 && fallback_name != NULL && fallback_name->length > 0) {
    shown_name = (unsigned short*)fallback_name->str;
    shown_name_len = (int)fallback_name->length;
  }
  goCefDownloadEvent(handle,
      item->get_id != NULL ? item->get_id(item) : 0,
      item->get_received_bytes != NULL ? item->get_received_bytes(item) : 0,
      item->get_total_bytes != NULL ? item->get_total_bytes(item) : -1,
      state, reason, cancellable, paused,
      shown_name, shown_name_len,
      path != NULL ? (unsigned short*)path->str : (unsigned short*)empty,
      path != NULL ? (int)path->length : 0);
  if (name != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)name);
  if (path != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)path);
}

static int CEF_CALLBACK can_download(cef_download_handler_t* self,
                                     cef_browser_t* browser,
                                     const cef_string_t* url,
                                     const cef_string_t* method) {
  int secure = shim_secure_browser(browser);
  (void)self;
  (void)method;
  /* CEF invokes this hook for a user-initiated download action. */
  if (secure != 0) {
    secure_refused(secure, 1, NULL, url);
    return 0;
  }
  return 1;
}

static int CEF_CALLBACK on_before_download(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, const cef_string_t* suggested_name,
    cef_before_download_callback_t* callback) {
  int secure = shim_secure_browser(browser);
  (void)self;

  if (secure != 0) { /* never continued: CEF cancels the target it cannot name */
    secure_refused(secure, 2, item, NULL);
    return 1;
  }
  if (callback == NULL || callback->cont == NULL) return 0;
  report_download(browser, item, SHIM_DOWNLOAD_AWAITING_SAVE, 0, suggested_name);
  cef_string_t empty_path = {0};
  /* Synchronous continuation needs no retained callback reference. */
  callback->cont(callback, &empty_path, 1);
  return 1;
}

static void CEF_CALLBACK on_download_updated(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, cef_download_item_callback_t* callback) {
  (void)self;
  if (item == NULL || item->is_valid == NULL || !item->is_valid(item)) return;
  int secure = shim_secure_browser(browser);
  if (secure != 0) {
    if (item->is_canceled != NULL && item->is_canceled(item)) return;
    if (callback != NULL && callback->cancel != NULL) callback->cancel(callback);
    secure_refused(secure, 3, item, NULL);
    return;
  }
  unsigned int id = item->get_id != NULL ? item->get_id(item) : 0;
  int state = SHIM_DOWNLOAD_IN_PROGRESS;
  if (item->is_complete != NULL && item->is_complete(item))
    state = SHIM_DOWNLOAD_COMPLETE;
  else if (item->is_canceled != NULL && item->is_canceled(item))
    state = SHIM_DOWNLOAD_CANCELLED;
  else if (item->is_interrupted != NULL && item->is_interrupted(item))
    state = SHIM_DOWNLOAD_INTERRUPTED;
  int cancellable = 0;
  if (state == SHIM_DOWNLOAD_IN_PROGRESS)
    cancellable = cancel_remember(id, callback);
  else
    cancel_forget(id);
  report_download(browser, item, state, cancellable, NULL);
}

void shim_download_install(cef_download_handler_t* handler) {
  if (handler == NULL) return;
  handler->can_download = can_download;
  handler->on_before_download = on_before_download;
  handler->on_download_updated = on_download_updated;
}
