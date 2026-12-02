//go:build windows || darwin || linux

/* User-initiated downloads are saved without a dialog to the file Go names
 * (goCefDownloadTarget: the Admin download folder or the system Downloads
 * folder, with a free file name). When Go refuses, the download is cancelled
 * at its first update and the Downloads view shows why; when no target
 * authority is installed, CEF's native Save As dialog asks instead.
 * Observations carry the file name and saved path (the Downloads view lists
 * them and opens or reveals the file) but never the source URL. The Downloads view is the only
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
  int browser_id; /* owner of the download (a sweep may filter by it) */
  cef_download_item_callback_t* callback;
} g_cancel[SHIM_DOWNLOAD_CANCEL_SLOTS];

/* The one place a remembered callback is released: the slot is emptied first,
 * so the terminal update and the shutdown sweep can both reach the same slot
 * and only the first one releases. */
static void cancel_release(int i) {
  cef_download_item_callback_t* cb = g_cancel[i].callback;
  g_cancel[i].callback = NULL;
  g_cancel[i].id = 0;
  g_cancel[i].browser_id = 0;
  if (cb != NULL) cb->base.release(&cb->base);
}

static void cancel_forget(unsigned int id) {
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++)
    if (g_cancel[i].callback != NULL && g_cancel[i].id == id) cancel_release(i);
}

/* Releases the callbacks remembered for browser_id, or every remembered
 * callback when browser_id is 0 (shutdown, before cef_shutdown: the only
 * caller). A tab close does not sweep: its download keeps running and stays
 * controllable, and its terminal update releases it via cancel_forget; only a
 * download with no terminal update before exit is left for this sweep.
 * Returns how many were released. UI thread only, like the table. */
int shim_download_release_callbacks(int browser_id) {
  int released = 0;
  if (browser_id < 0) return 0;
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++) {
    if (g_cancel[i].callback == NULL) continue;
    if (browser_id != 0 && g_cancel[i].browser_id != browser_id) continue;
    cancel_release(i);
    released++;
  }
  return released;
}

/* Downloads Go refused a save location for, cancelled at their first update.
 * Touched only on the CEF UI thread, like the cancel table. */
enum { SHIM_DOWNLOAD_PATH_CAP = 4096, SHIM_DOWNLOAD_REFUSED_SLOTS = 32 };
static unsigned int g_refused[SHIM_DOWNLOAD_REFUSED_SLOTS];
static int g_refused_next;

static int refused_contains(unsigned int id) {
  for (int i = 0; i < SHIM_DOWNLOAD_REFUSED_SLOTS; i++)
    if (id != 0 && g_refused[i] == id) return 1;
  return 0;
}

static void refused_remember(unsigned int id) {
  if (refused_contains(id)) return;
  g_refused[g_refused_next] = id; /* oldest entry is overwritten: it was cancelled long ago */
  g_refused_next = (g_refused_next + 1) % SHIM_DOWNLOAD_REFUSED_SLOTS;
}

static void refused_forget(unsigned int id) {
  for (int i = 0; i < SHIM_DOWNLOAD_REFUSED_SLOTS; i++)
    if (g_refused[i] == id) g_refused[i] = 0;
}

/* Keeps the newest callback for an in-progress download. Returns 0 when all
 * slots hold other live downloads; that download then cannot be cancelled
 * from the Downloads view and Go reports it. */
static int cancel_remember(unsigned int id, int browser_id,
                           cef_download_item_callback_t* cb) {
  if (cb == NULL) return 0;
  cancel_forget(id);
  for (int i = 0; i < SHIM_DOWNLOAD_CANCEL_SLOTS; i++) {
    if (g_cancel[i].callback == NULL) {
      cb->base.add_ref(&cb->base);
      g_cancel[i].id = id;
      g_cancel[i].browser_id = browser_id;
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
  /* Each download callback owns the references CEF hands it (download_handler
   * cpptoc) and releases them once; here the check above was the last use. */
  if (browser != NULL) browser->base.release(&browser->base);
  (void)self;
  (void)method;
  /* CEF invokes this hook for a user-initiated download action. */
  if (secure != 0) {
    secure_refused(secure, 1, NULL, url);
    return 0;
  }
  return 1;
}

static int before_download(cef_browser_t* browser, cef_download_item_t* item,
    const cef_string_t* suggested_name, cef_before_download_callback_t* callback) {
  int secure = shim_secure_browser(browser);
  if (secure != 0) { /* never continued: CEF cancels the target it cannot name */
    secure_refused(secure, 2, item, NULL);
    return 1;
  }
  if (callback == NULL || callback->cont == NULL) return 0;
  int handle = browser != NULL && browser->get_identifier != NULL
      ? shim_table_find_by_browser_id(browser->get_identifier(browser)) : 0;
  unsigned int id = item != NULL && item->get_id != NULL ? item->get_id(item) : 0;
  int n = -1;
  if (handle != 0 && id != 0) {
    unsigned short target[SHIM_DOWNLOAD_PATH_CAP];
    n = goCefDownloadTarget(handle, id,
        suggested_name != NULL ? (unsigned short*)suggested_name->str : NULL,
        suggested_name != NULL ? (int)suggested_name->length : 0,
        target, SHIM_DOWNLOAD_PATH_CAP);
    if (n > 0) {
      cef_string_t path;
      shim_set_str(&path, target, n);
      /* CEF copies the path before cont returns; the stack buffer may go. */
      callback->cont(callback, &path, 0);
      return 1;
    }
    if (n == 0) {
      refused_remember(id);
      return 1; /* never continued; on_download_updated cancels it */
    }
  }
  report_download(browser, item, SHIM_DOWNLOAD_AWAITING_SAVE, 0, suggested_name);
  cef_string_t empty_path = {0};
  /* Synchronous continuation needs no retained callback reference. */
  callback->cont(callback, &empty_path, 1);
  return 1;
}

static void release_download_args(cef_browser_t* browser,
    cef_download_item_t* item, cef_base_ref_counted_t* callback) {
  if (callback != NULL) callback->release(callback);
  if (item != NULL) item->base.release(&item->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

static int CEF_CALLBACK on_before_download(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, const cef_string_t* suggested_name,
    cef_before_download_callback_t* callback) {
  (void)self;
  int handled = before_download(browser, item, suggested_name, callback);
  release_download_args(browser, item, callback != NULL ? &callback->base : NULL);
  return handled;
}

/* cancel_remember keeps its own reference to callback (add_ref), so the one
 * CEF handed this call is released here like the others. */
static void download_updated(cef_browser_t* browser,
    cef_download_item_t* item, cef_download_item_callback_t* callback) {
  if (item == NULL || item->is_valid == NULL || !item->is_valid(item)) return;
  int secure = shim_secure_browser(browser);
  if (secure != 0) {
    if (item->is_canceled != NULL && item->is_canceled(item)) return;
    if (callback != NULL && callback->cancel != NULL) callback->cancel(callback);
    secure_refused(secure, 3, item, NULL);
    return;
  }
  unsigned int id = item->get_id != NULL ? item->get_id(item) : 0;
  if (refused_contains(id)) {
    /* Go refused a save location and already reported the failure. */
    if (item->is_canceled != NULL && item->is_canceled(item)) refused_forget(id);
    else if (callback != NULL && callback->cancel != NULL) callback->cancel(callback);
    return;
  }
  int state = SHIM_DOWNLOAD_IN_PROGRESS;
  if (item->is_complete != NULL && item->is_complete(item))
    state = SHIM_DOWNLOAD_COMPLETE;
  else if (item->is_canceled != NULL && item->is_canceled(item))
    state = SHIM_DOWNLOAD_CANCELLED;
  else if (item->is_interrupted != NULL && item->is_interrupted(item))
    state = SHIM_DOWNLOAD_INTERRUPTED;
  int cancellable = 0;
  if (state == SHIM_DOWNLOAD_IN_PROGRESS)
    cancellable = cancel_remember(id,
        browser != NULL && browser->get_identifier != NULL ? browser->get_identifier(browser) : 0,
        callback);
  else
    cancel_forget(id);
  report_download(browser, item, state, cancellable, NULL);
}

static void CEF_CALLBACK on_download_updated(
    cef_download_handler_t* self, cef_browser_t* browser,
    cef_download_item_t* item, cef_download_item_callback_t* callback) {
  (void)self;
  download_updated(browser, item, callback);
  release_download_args(browser, item, callback != NULL ? &callback->base : NULL);
}

void shim_download_install(cef_download_handler_t* handler) {
  if (handler == NULL) return;
  handler->can_download = can_download;
  handler->on_before_download = on_before_download;
  handler->on_download_updated = on_download_updated;
}
