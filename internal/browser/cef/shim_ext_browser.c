//go:build windows || darwin || linux

/* Live browser extensions in the browser process: the script channel to the
 * hidden chrome://extensions page and the folder chooser Chrome's own
 * "Load unpacked" opens. Go owns every decision; this file moves strings and
 * answers a dialog only for the bound browser while a folder is armed. */

#include "shim_internal.h"
#include "include/capi/cef_dialog_handler_capi.h"

extern void goCefExtResult(int handle, const unsigned short* call_id,
                           int call_len, int ok, const unsigned short* payload,
                           int payload_len);
extern void goCefExtLoaded(int handle);
extern void goCefExtLoadError(int handle, int code, const unsigned short* text,
                              int text_len);
extern void goCefExtDialog(int handle, int mode, int supplied, int expired, int armed);

fp_string_list_alloc_t p_cef_string_list_alloc = NULL;
fp_string_list_append_t p_cef_string_list_append = NULL;
fp_string_list_free_t p_cef_string_list_free = NULL;

static int g_ext_handle = 0;
static unsigned short g_folder[EXT_FOLDER_CAP];
static int g_folder_len = 0;
static unsigned long long g_folder_armed_ms = 0;
static cef_dialog_handler_t* g_dialog = NULL;

#define EXT_ARM_TTL_MS 30000ull

int shim_ext_bind(int handle) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host;
  cef_runtime_style_t style;
  if (browser == NULL) return 1;
  /* chrome://extensions only exists in a Chrome-style browser; CEF gives an
   * Alloy-style one no extension pages, so name that cause up front. */
  host = browser->get_host(browser);
  if (host == NULL) return 1;
  style = host->get_runtime_style(host);
  host->base.release(&host->base);
  if (style != CEF_RUNTIME_STYLE_CHROME) return 2;
  g_ext_handle = handle;
  return 0;
}

void shim_ext_unbind(int handle) {
  if (handle == g_ext_handle) {
    g_ext_handle = 0;
    g_folder_len = 0;
  }
}

/* Set around the control browser's synchronous creation, so callbacks CEF makes
 * inside it already see the pending handle as the control browser. */
static int g_ext_creating = 0;

void shim_ext_creation_begin(void) { g_ext_creating = 1; }

int shim_ext_creation_end(int handle) {
  g_ext_creating = 0;
  return handle != 0 ? shim_ext_bind(handle) : 1;
}

int shim_ext_is_control(int handle) {
  return handle != 0 && (handle == g_ext_handle || (g_ext_creating && handle == g_pending_handle));
}

int shim_ext_run(const unsigned short* call_id, int call_len,
                 const unsigned short* script, int script_len) {
  cef_browser_t* browser = shim_table_get(g_ext_handle);
  cef_frame_t* frame;
  cef_process_message_t* message;
  cef_list_value_t* list;
  if (g_ext_handle == 0 || browser == NULL) return 1;
  if (call_id == NULL || call_len <= 0 || call_len > EXT_CALL_CAP ||
      script == NULL || script_len <= 0 || script_len > EXT_SCRIPT_CAP)
    return 2;
  frame = browser->get_main_frame != NULL ? browser->get_main_frame(browser) : NULL;
  if (frame == NULL) return 1;
  if (!shim_frame_url_has_prefix(frame, EXT_URL_PREFIX)) {
    frame->base.release(&frame->base);
    return 3;
  }
  message = shim_read_message("gormlin.ext.run.v1", 2);
  list = message != NULL && message->get_argument_list != NULL
             ? message->get_argument_list(message) : NULL;
  if (list == NULL) {
    if (message != NULL) message->base.release(&message->base);
    frame->base.release(&frame->base);
    return 1;
  }
  shim_read_set_text(list, 0, call_id, call_len);
  shim_read_set_text(list, 1, script, script_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_RENDERER, message);
  frame->base.release(&frame->base);
  return 0;
}

int shim_ext_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* list;
  unsigned short *id = NULL, *payload = NULL;
  int id_len = 0, payload_len = 0, ok = 0, handle, good;
  if (!shim_read_name_is(message, "gormlin.ext.result.v1")) return 0;
  handle = browser != NULL && browser->get_identifier != NULL
               ? shim_table_find_by_browser_id(browser->get_identifier(browser)) : 0;
  /* Only the control browser's main frame is admitted; anything else is
   * dropped before it reaches Go. */
  if (source != PID_RENDERER || handle == 0 || handle != g_ext_handle ||
      frame == NULL || !frame->is_main(frame) ||
      message->get_argument_list == NULL) return 1;
  if (!shim_frame_url_has_prefix(frame, EXT_URL_PREFIX)) {
    goCefExtMismatch(handle, 1);
    return 1;
  }
  list = message->get_argument_list(message);
  if (list == NULL) return 1;
  good = list->get_size(list) == 3 && shim_read_arg_int(list, 1, &ok) &&
         shim_read_arg_text(list, 0, EXT_CALL_CAP, &id, &id_len) == 0 &&
         shim_read_arg_text(list, 2, EXT_RESULT_CAP, &payload, &payload_len) == 0;
  list->base.release(&list->base);
  if (good) goCefExtResult(handle, id, id_len, ok, payload, payload_len);
  else goCefExtResult(handle, NULL, 0, 0, NULL, 0);
  free(id);
  free(payload);
  return 1;
}

void shim_ext_load_end(cef_browser_t* browser, cef_frame_t* frame, int handle) {
  static const char prefix[] = "chrome://extensions";
  cef_string_userfree_t url;
  size_t i, n = sizeof(prefix) - 1;
  int match = 1;
  (void)browser;
  if (frame == NULL || frame->get_url == NULL) return;
  url = frame->get_url(frame);
  if (url == NULL) return;
  if (url->length < n) match = 0;
  for (i = 0; match && i < n; i++)
    if (((const unsigned short*)url->str)[i] != (unsigned short)prefix[i]) match = 0;
  p_cef_string_userfree_utf16_free((void*)url);
  if (match) goCefExtLoaded(handle);
}

/* A main-frame load of the control browser failed or was refused. */
void shim_ext_load_error(int handle, int code, const cef_string_t* text) {
  if (!shim_ext_is_control(handle)) return;
  goCefExtLoadError(handle, code,
                    text != NULL ? (const unsigned short*)text->str : NULL,
                    text != NULL ? (int)text->length : 0);
}

int shim_ext_dialog_arm(const unsigned short* folder, int folder_len) {
  if (g_ext_handle == 0 || shim_table_get(g_ext_handle) == NULL) return 1;
  if (folder == NULL || folder_len <= 0 || folder_len > EXT_FOLDER_CAP) return 2;
  if (p_cef_string_list_alloc == NULL || p_cef_string_list_append == NULL ||
      p_cef_string_list_free == NULL) return 3;
  memcpy(g_folder, folder, (size_t)folder_len * sizeof(unsigned short));
  g_folder_len = folder_len;
  g_folder_armed_ms = shim_now_ms();
  return 0;
}

void shim_ext_dialog_disarm(void) { g_folder_len = 0; }

/* loadUnpacked's directory chooser can arrive as FILE_DIALOG_OPEN on Windows and Linux.
 * Supply its managed directory only during the bound control browser's arm. */
static int CEF_CALLBACK on_file_dialog(cef_dialog_handler_t* self,
    cef_browser_t* browser, cef_file_dialog_mode_t mode,
    const cef_string_t* title, const cef_string_t* default_file_path,
    cef_string_list_t accept_filters, cef_string_list_t accept_extensions,
    cef_string_list_t accept_descriptions, cef_file_dialog_callback_t* callback) {
  int handle = browser != NULL && browser->get_identifier != NULL
                   ? shim_table_find_by_browser_id(browser->get_identifier(browser)) : 0;
  int answered = 0;
  int armed = g_folder_len > 0;
  int expired = armed && shim_now_ms() - g_folder_armed_ms > EXT_ARM_TTL_MS;
  int open_chooser = mode == FILE_DIALOG_OPEN_FOLDER;
#if defined(_WIN32) || defined(__linux__)
  open_chooser = open_chooser || mode == FILE_DIALOG_OPEN;
#endif
  (void)self; (void)title; (void)default_file_path; (void)accept_filters;
  (void)accept_extensions; (void)accept_descriptions;
  if (expired) g_folder_len = 0;
  if (handle != 0 && handle == g_ext_handle && g_folder_len > 0 &&
      open_chooser && callback != NULL && callback->cont != NULL) {
    cef_string_t path;
    cef_string_list_t list = p_cef_string_list_alloc();
    if (list != NULL) {
      shim_set_str(&path, g_folder, g_folder_len);
      p_cef_string_list_append(list, &path);
      g_folder_len = 0;
      callback->cont(callback, list);
      p_cef_string_list_free(list);
      answered = 1;
    }
  }
  if (handle != 0 && handle == g_ext_handle) goCefExtDialog(handle, (int)mode, answered, expired, armed);
  if (callback != NULL) callback->base.release(&callback->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return answered;
}

static cef_dialog_handler_t* CEF_CALLBACK get_dialog_handler(cef_client_t* self) {
  (void)self;
  g_dialog->base.add_ref(&g_dialog->base);
  return g_dialog;
}

void shim_ext_dialog_install(cef_client_t* client) {
  if (client == NULL) return;
  if (g_dialog == NULL) {
    g_dialog = (cef_dialog_handler_t*)shim_rc_new(sizeof(*g_dialog));
    if (g_dialog == NULL) return;
    g_dialog->on_file_dialog = on_file_dialog;
  }
  client->get_dialog_handler = get_dialog_handler;
}

/* Mac page browsers appear after creation returns. The control browser is
 * marked here, while its creation window is open, so its first load events
 * are not lost before the Go-side bind (which still checks the style). */
void shim_ext_adopt_pending(int handle) {
  if (g_ext_creating && handle != 0) g_ext_handle = handle;
}
