#ifndef CEF_SHIM_PAGE_PERMISSION_STORE_H
#define CEF_SHIM_PAGE_PERMISSION_STORE_H

/* Chromium's own copy of page-permission answers in the content profile
 * (shim_page_permission_chromium.c, _sweep.c). CEF-free: included by Go. */

#define PP_SWEEP_TEXT_CAP 2048

/* One content-settings preference cleared at startup. */
typedef struct {
  char pref[64];            /* exceptions preference suffix, e.g. geolocation */
  int held;                 /* entries Chromium held; -1 unreadable */
  int left;                 /* entries after clearing; -1 unreadable */
  int cleared;              /* 1 when set_preference accepted the reset */
  int default_cleared;      /* same for profile.default_content_setting_values */
  int partitioned_held, partitioned_left, partitioned_cleared;
  int default_present, default_readback_type, default_readback_int;
  int keys_listed;          /* 0 when libcef's string-list exports are missing */
  char error[160];
  unsigned short held_text[PP_SWEEP_TEXT_CAP]; /* "pattern=setting;..." */
  int held_text_len;
  int held_text_truncated;
} shim_pp_sweep_t;

/* index walks every preference Gormlin governs; returns 0 past the end.
 * CEF UI thread only. */
int shim_page_permission_sweep(int index, shim_pp_sweep_t* out);

/* Mapping of a CEF permission bit (media: CEF_MEDIA_PERMISSION_* bit) to its
 * cef_content_setting_types_t value and preference name; 0 when unmapped. */
int shim_page_permission_kind_info(int media, int bit, int* type, char* pref, int cap);

/* Compatibility entry point: the captured allow argument is ignored and the
 * current owner determines Chromium's derived shadow.
 * Returns the readback cef_content_setting_values_t, -1 when the permission
 * has no Chromium setting, -2 when the content context is unavailable. */
int shim_page_permission_mirror(const unsigned short* origin, int origin_len,
                                int media, int bit, int allow);

/* Current-owner variants. -3 leaves the original callback pending on a stale
 * admission; -4 leaves it pending when shadow ownership cannot be reserved;
 * -5 means consumed but the native shadow/readback remains unconfirmed. */
int shim_page_permission_respond_current(unsigned long long request_id, int decision,
    int mode, unsigned long long revision, unsigned long long session_revision);
int shim_page_permission_mirror_current(unsigned long long epoch,
    const unsigned short* origin, int origin_len, int media, int bit,
    unsigned long long* revision, int* decision);
int shim_page_permission_reconcile(unsigned long long epoch);
int shim_page_permission_reconcile_claim(unsigned long long epoch,unsigned long long request_id);
int shim_page_permission_cancel(unsigned long long epoch,unsigned long long request_id,
    unsigned long long browser,unsigned long long profile);
int shim_page_permission_effect_reconcile(unsigned long long epoch,unsigned long long request_id,
    unsigned long long browser,unsigned long long profile,unsigned long long revision,unsigned long long session_revision);
int shim_page_permission_effect_release(unsigned long long epoch,unsigned long long request_id,
    unsigned long long browser,unsigned long long profile);

/* kind 1 content, 2 shell. apply_light sets the light web default first.
 * Returns the cef_color_variant_t mode read back, -1 without a context. */

#endif
