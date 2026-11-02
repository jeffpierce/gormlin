//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_permission_store.h"

/* Chromium stores every answer and answers later requests from that copy; each
 * Gormlin answer is followed by setting Chromium to what the rules say. */

extern void goCefPagePermissionChromium(int handle, unsigned long long request_id,
    int cause, int mode, int media, unsigned int requested,
    const unsigned short* origin, int origin_len, int* values, int embargo);

#define PP_NONE CEF_CONTENT_SETTING_TYPE_NUM_VALUES

typedef struct {
  cef_content_setting_types_t type;
  const char* pref; /* content_settings_registry.cc name, '-' -> '_' */
} pp_kind_t;

/* Index = CEF_PERMISSION_TYPE_* bit. Bit -> RequestType per CEF
 * permission_prompt.cc; RequestType -> type per Chromium request_type.cc. */
static const pp_kind_t k_prompt[] = {
  {CEF_CONTENT_SETTING_TYPE_AR, "ar"},
  {CEF_CONTENT_SETTING_TYPE_CAMERA_PAN_TILT_ZOOM, "camera_pan_tilt_zoom"},
  {CEF_CONTENT_SETTING_TYPE_MEDIASTREAM_CAMERA, "media_stream_camera"},
  {CEF_CONTENT_SETTING_TYPE_CAPTURED_SURFACE_CONTROL, "captured_surface_control"},
  {CEF_CONTENT_SETTING_TYPE_CLIPBOARD_READ_WRITE, "clipboard"},
  {CEF_CONTENT_SETTING_TYPE_TOP_LEVEL_STORAGE_ACCESS, "top_level_storage_access"},
  {PP_NONE, NULL}, /* disk_quota: never persisted */
  {CEF_CONTENT_SETTING_TYPE_LOCAL_FONTS, "local_fonts"},
  {CEF_CONTENT_SETTING_TYPE_GEOLOCATION, "geolocation"},
  {CEF_CONTENT_SETTING_TYPE_HAND_TRACKING, "hand_tracking"},
  {PP_NONE, NULL}, /* identity_provider: FedCM keeps its own registry */
  {CEF_CONTENT_SETTING_TYPE_IDLE_DETECTION, "idle_detection"},
  {CEF_CONTENT_SETTING_TYPE_MEDIASTREAM_MIC, "media_stream_mic"},
  {CEF_CONTENT_SETTING_TYPE_MIDI_SYSEX, "midi_sysex"},
  /* multiple_downloads: download_request_limiter.cc persists this type itself. */
  {CEF_CONTENT_SETTING_TYPE_AUTOMATIC_DOWNLOADS, "automatic_downloads"},
  {CEF_CONTENT_SETTING_TYPE_NOTIFICATIONS, "notifications"},
  {CEF_CONTENT_SETTING_TYPE_KEYBOARD_LOCK, "keyboard_lock"},
  {CEF_CONTENT_SETTING_TYPE_POINTER_LOCK, "pointer_lock"},
#if defined(_WIN32)
  {CEF_CONTENT_SETTING_TYPE_PROTECTED_MEDIA_IDENTIFIER, "protected_media_identifier"},
#else
  {PP_NONE, NULL}, /* registered on Windows, ChromeOS and Android only */
#endif
  {PP_NONE, NULL}, /* register_protocol_handler: ProtocolHandlerRegistry */
  {CEF_CONTENT_SETTING_TYPE_STORAGE_ACCESS, "storage_access"},
  {CEF_CONTENT_SETTING_TYPE_VR, "vr"},
  {CEF_CONTENT_SETTING_TYPE_WEB_APP_INSTALLATION, "web_app_installation"},
  {CEF_CONTENT_SETTING_TYPE_WINDOW_MANAGEMENT, "window_placement"},
  {PP_NONE, NULL}, /* file_system_access: FileSystemAccessPermissionContext */
  {PP_NONE, NULL}, /* local_network_access: not raised by CEF 154 */
  {CEF_CONTENT_SETTING_TYPE_LOCAL_NETWORK, "local_network"},
  {CEF_CONTENT_SETTING_TYPE_LOOPBACK_NETWORK, "loopback_network"},
  {CEF_CONTENT_SETTING_TYPE_SENSORS, "sensors"},
};

/* Index = CEF_MEDIA_PERMISSION_* bit; screen capture is never persisted. */
static const pp_kind_t k_media[] = {
  {CEF_CONTENT_SETTING_TYPE_MEDIASTREAM_MIC, "media_stream_mic"},
  {CEF_CONTENT_SETTING_TYPE_MEDIASTREAM_CAMERA, "media_stream_camera"},
  {PP_NONE, NULL},
  {PP_NONE, NULL},
};

int shim_pp_kind(int media, int bit, cef_content_setting_types_t* type,
                 const char** pref) {
  const pp_kind_t* table = media ? k_media : k_prompt;
  int n = media ? (int)(sizeof(k_media) / sizeof(k_media[0]))
                : (int)(sizeof(k_prompt) / sizeof(k_prompt[0]));
  if (bit < 0 || bit >= n || table[bit].pref == NULL) return 0;
  if (type != NULL) *type = table[bit].type;
  if (pref != NULL) *pref = table[bit].pref;
  return 1;
}

int shim_page_permission_kind_info(int media, int bit, int* type, char* pref,
                                   int cap) {
  cef_content_setting_types_t t;
  const char* name;
  int i = 0;
  if (!shim_pp_kind(media, bit, &t, &name)) return 0;
  if (type != NULL) *type = (int)t;
  for (; pref != NULL && i < cap - 1 && name[i] != '\0'; i++) pref[i] = name[i];
  if (pref != NULL && cap > 0) pref[i] = '\0';
  return 1;
}

static unsigned short ascii_lower(unsigned short c) {
  return (c >= 'A' && c <= 'Z') ? (unsigned short)(c + 32) : c;
}

int shim_pp_origin_equal(const unsigned short* a, int alen,
                         const unsigned short* b, int blen) {
  while (alen > 0 && a[alen - 1] == '/') alen--;
  while (blen > 0 && b[blen - 1] == '/') blen--;
  if (alen != blen || alen == 0) return 0;
  for (int i = 0; i < alen; i++)
    if (ascii_lower(a[i]) != ascii_lower(b[i])) return 0;
  return 1;
}

/* scheme://authority of an http(s) url, or 0 for any other url or no fit. */
static int url_origin(const cef_string_t* url, unsigned short* out, int cap) {
  size_t i, end, n;
  if (url == NULL || url->str == NULL) return 0;
  n = url->length;
  for (i = 1; i + 2 < n; i++)
    if (url->str[i] == ':' && url->str[i + 1] == '/' && url->str[i + 2] == '/') break;
  if ((i != 4 && i != 5) || i + 2 >= n) return 0;
  for (size_t k = 0; k < 4; k++)
    if (ascii_lower(url->str[k]) != (unsigned short)"http"[k]) return 0;
  if (i == 5 && ascii_lower(url->str[4]) != 's') return 0;
  for (end = i + 3; end < n; end++)
    if (url->str[end] == '/' || url->str[end] == '?' || url->str[end] == '#') break;
  if (end == i + 3 || end > (size_t)cap) return 0;
  memcpy(out, url->str, end * sizeof(unsigned short));
  return (int)end;
}

void shim_pp_target_fill(pp_target_t* t, cef_browser_t* browser, int handle,
                         int media, uint32_t requested, const cef_string_t* origin) {
  cef_frame_t* frame = NULL;
  memset(t, 0, sizeof(*t));
  t->handle = handle;
  t->browser_id = browser != NULL ? browser->get_identifier(browser) : -1;
  t->media = media;
  t->requested = requested;
  if (origin != NULL && origin->str != NULL && origin->length <= PP_URL_CAP) {
    memcpy(t->origin, origin->str, origin->length * sizeof(unsigned short));
    t->origin_len = (int)origin->length;
  }
  if (browser != NULL && browser->get_main_frame != NULL) frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    cef_string_userfree_t url = frame->get_url(frame);
    t->top_len = url_origin(url, t->top, PP_URL_CAP);
    if (url != NULL) p_cef_string_userfree_utf16_free((void*)url);
    frame->base.release(&frame->base);
  }
  if (t->top_len == 0) {
    memcpy(t->top, t->origin, (size_t)t->origin_len * sizeof(unsigned short));
    t->top_len = t->origin_len;
  }
}

/* Sets (DEFAULT/ALLOW modes) and reads back one setting; -2 when unusable. */
int shim_pp_apply_one(const unsigned short* origin, int origin_len,
                      const unsigned short* top, int top_len,
                      cef_content_setting_types_t type, int mode) {
  cef_request_context_t* ctx = shim_context_for_kind(1);
  cef_string_t o, tl;
  if (ctx == NULL || ctx->set_content_setting == NULL ||
      ctx->get_content_setting == NULL || origin_len <= 0 || top_len <= 0)
    return -2;
  shim_set_str(&o, origin, origin_len);
  shim_set_str(&tl, top, top_len);
  if (mode == PP_MODE_DEFAULT)
    ctx->set_content_setting(ctx, &o, &tl, type, CEF_CONTENT_SETTING_VALUE_DEFAULT);
  else if (mode == PP_MODE_ALLOW)
    ctx->set_content_setting(ctx, &o, &tl, type, CEF_CONTENT_SETTING_VALUE_ALLOW);
  return (int)ctx->get_content_setting(ctx, &o, &tl, type);
}

/* Embargo counts (permission_decision_auto_blocker.cc) live per origin. */
int shim_pp_embargo_clear(const unsigned short* origin, int origin_len) {
  const cef_content_setting_types_t type =
      CEF_CONTENT_SETTING_TYPE_PERMISSION_AUTOBLOCKER_DATA;
  cef_request_context_t* ctx = shim_context_for_kind(1);
  cef_value_t* held;
  cef_string_t o;
  if (ctx == NULL || ctx->get_website_setting == NULL ||
      ctx->set_website_setting == NULL || origin_len <= 0)
    return -1;
  shim_set_str(&o, origin, origin_len);
  held = ctx->get_website_setting(ctx, &o, NULL, type);
  if (held == NULL) return 0;
  held->base.release(&held->base);
  ctx->set_website_setting(ctx, &o, NULL, type, NULL);
  held = ctx->get_website_setting(ctx, &o, NULL, type);
  if (held == NULL) return 1;
  held->base.release(&held->base);
  return -1;
}

void shim_pp_settle(const pp_target_t* t, unsigned long long request_id,
                    int cause, int mode) {
  int values[32];
  cef_content_setting_types_t type;
  if (mode == PP_MODE_ONCE && !shim_pp_once_add(t, request_id)) {
    mode = PP_MODE_DEFAULT; /* no room to track the grant: keep nothing */
    cause = PP_CAUSE_ONCE_TABLE_FULL;
  }
  for (int bit = 0; bit < 32; bit++) {
    values[bit] = -1;
    if ((t->requested & (1u << bit)) == 0 || !shim_pp_kind(t->media, bit, &type, NULL))
      continue;
    values[bit] = shim_pp_apply_one(t->origin, t->origin_len, t->top, t->top_len, type, mode);
  }
  int embargo = shim_pp_embargo_clear(t->origin, t->origin_len);
  goCefPagePermissionChromium(t->handle, request_id, cause, mode, t->media,
      (unsigned int)t->requested, t->origin, t->origin_len, values, embargo);
}

int shim_page_permission_mirror(const unsigned short* origin, int origin_len,
                                int media, int bit, int allow) {
  cef_content_setting_types_t type;
  if (!shim_pp_kind(media, bit, &type, NULL)) return -1;
  shim_pp_once_forget(origin, origin_len, type);
  return shim_pp_apply_one(origin, origin_len, origin, origin_len, type,
                           allow ? PP_MODE_ALLOW : PP_MODE_DEFAULT);
}
