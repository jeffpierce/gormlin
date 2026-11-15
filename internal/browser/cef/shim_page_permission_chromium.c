//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_permission_store.h"

/* Chromium stores every answer and answers later requests from that copy; each
 * Gormlin answer is followed by setting Chromium to what the rules say. */

extern void goCefPagePermissionChromium(int handle, unsigned long long request_id,
    int cause, int mode, int media, unsigned int requested,
    const unsigned short* origin, int origin_len, int* values, int embargo, int confirmed,
    unsigned long long epoch, unsigned long long browser_key,
    unsigned long long profile, int kind);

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

/* Sets (DEFAULT/ALLOW modes) and reads back one setting; -2 when unusable. */
int shim_pp_apply_one(cef_request_context_t* ctx, const unsigned short* origin, int origin_len,
                      const unsigned short* top, int top_len,
                      cef_content_setting_types_t type, int mode) {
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
  else if (mode == PP_MODE_BLOCK)
    ctx->set_content_setting(ctx, &o, &tl, type, CEF_CONTENT_SETTING_VALUE_BLOCK);
  return (int)ctx->get_content_setting(ctx, &o, &tl, type);
}

/* Embargo counts (permission_decision_auto_blocker.cc) live per origin. */
int shim_pp_embargo_clear(cef_request_context_t* ctx, const unsigned short* origin, int origin_len) {
  const cef_content_setting_types_t type =
      CEF_CONTENT_SETTING_TYPE_PERMISSION_AUTOBLOCKER_DATA;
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

int shim_pp_settle(const pp_target_t* t, unsigned long long request_id,
                    int cause, int mode) {
  int values[32];
  int settled=1;
  cef_content_setting_types_t type;
  for (int bit = 0; bit < 32; bit++) {
    values[bit] = -1;
    if ((t->requested & (1u << bit)) == 0 || !shim_pp_kind(t->media, bit, &type, NULL))
      continue;
    /* The callback can publish a newer owner intent reentrantly. The mode
     * supplied before cont() is an observation, never final policy. */
    int effective = shim_pp_policy_mode(t,request_id,bit,type);
    if (!shim_pp_shadow_capture(t)) values[bit]=-2;
    else values[bit] = shim_pp_apply_one(t->context, t->origin, t->origin_len, t->top, t->top_len, type, effective);
    if(values[bit]<0 || (effective==PP_MODE_ALLOW && values[bit]!=CEF_CONTENT_SETTING_VALUE_ALLOW) ||
        (effective==PP_MODE_BLOCK && values[bit]!=CEF_CONTENT_SETTING_VALUE_BLOCK))settled=0;
  }
  int embargo = shim_pp_embargo_clear(t->context, t->origin, t->origin_len);
  goCefPagePermissionChromium(t->handle, request_id, cause, mode, t->media,
      (unsigned int)t->requested, t->origin, t->origin_len, values, embargo, settled && embargo>=0,
      t->epoch, t->browser_key, t->profile, t->kind);
  return settled && embargo>=0;
}

int shim_page_permission_mirror(const unsigned short* origin, int origin_len,
                                int media, int bit, int allow) {
  unsigned long long revision=0;int decision=0;(void)allow;
  return shim_page_permission_mirror_current(shim_lifecycle_epoch,origin,
      origin_len,media,bit,&revision,&decision);
}

int shim_page_permission_mirror_current(unsigned long long epoch,
    const unsigned short* origin,int origin_len,int media,int bit,
    unsigned long long* revision,int* decision) {
  cef_content_setting_types_t type;
  if(!shim_pp_kind(media,bit,&type,NULL))return -1;
  pp_target_t t;memset(&t,0,sizeof(t));
  if(origin_len<=0 || origin_len>=PP_URL_CAP)return -2;
  t.epoch=epoch;t.kind=SHIM_CONTEXT_CONTENT;t.media=media;t.requested=1u<<bit;
  t.context=shim_context_for_kind(SHIM_CONTEXT_CONTENT);
  if(!t.context)return -2;
  pp_target_t borrowed=t;shim_pp_target_retain(&t,&borrowed);
  memcpy(t.origin,origin,origin_len*sizeof(*origin));t.origin_len=origin_len;
  memcpy(t.top,origin,origin_len*sizeof(*origin));t.top_len=origin_len;
  pp_policy_t p;shim_pp_policy_read(&t,0,&p);
  if(!p.valid){shim_pp_target_release(&t);return -3;}
  *revision=p.revision;*decision=p.states[bit];
  /* This write is ordinary-only. Reconcile captured embedding pairs through
   * each target's own current policy: secure absence is Ask, not inheritance. */
  if(p.states[bit]!=0)shim_pp_once_forget(t.context,origin,origin_len,type);
  if(!shim_pp_shadow_capture(&t)){shim_pp_target_release(&t);return -4;}
  shim_pp_apply_one(t.context,t.origin,t.origin_len,t.top,t.top_len,
      type,shim_pp_policy_mode(&t,0,bit,type));
  if(!shim_pp_shadow_reconcile(epoch)){shim_pp_target_release(&t);return -4;}
  shim_pp_policy_read(&t,0,&p);*revision=p.revision;*decision=p.states[bit];
  int expected=shim_pp_policy_mode(&t,0,bit,type);
  int result=shim_pp_apply_one(t.context,t.origin,t.origin_len,t.top,t.top_len,type,PP_MODE_LEAVE);
  pp_policy_t after;shim_pp_policy_read(&t,0,&after);
  if(!p.valid || !after.valid || p.revision!=after.revision ||
      p.session_revision!=after.session_revision || p.states[bit]!=after.states[bit])result=-3;
  else if(result<0 || (expected==PP_MODE_ALLOW && result!=CEF_CONTENT_SETTING_VALUE_ALLOW) ||
      (expected==PP_MODE_BLOCK && result!=CEF_CONTENT_SETTING_VALUE_BLOCK))result=-4;
  shim_pp_target_release(&t);return result;
}
