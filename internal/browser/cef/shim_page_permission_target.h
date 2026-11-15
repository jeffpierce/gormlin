#ifndef GORMLIN_PAGE_PERMISSION_TARGET_H
#define GORMLIN_PAGE_PERMISSION_TARGET_H

/* CEF UI-thread-only family ownership. Including this does not create a
 * document authority: epoch/key/profile identify native browser/profile only. */
#define PP_MODE_LEAVE 0
#define PP_MODE_DEFAULT 1
#define PP_MODE_ALLOW 2
#define PP_MODE_ONCE 3
#define PP_MODE_BLOCK 4
#define PP_CAUSE_ANSWERED 1
#define PP_CAUSE_WITHDRAWN 2
#define PP_CAUSE_BROWSER_CLOSED 3
#define PP_CAUSE_NAVIGATED 4
#define PP_CAUSE_TABLE_FULL 5
#define PP_CAUSE_ONCE_TABLE_FULL 6
#define PP_CAUSE_PROFILE_RETIRED 7
#define PP_CAUSE_SHUTDOWN 8
#define PP_CAUSE_TARGET_UNAVAILABLE 9
#define PP_CAUSE_HOST_CLOSING 10
#define PP_CAUSE_CANCELLED 12
#define PP_URL_CAP 512

typedef struct {
  int handle, browser_id, media, kind;
  uint64_t epoch, browser_key, profile;
  uint32_t requested;
  cef_request_context_t* context; /* owned exact requesting context */
  unsigned short origin[PP_URL_CAP], top[PP_URL_CAP];
  int origin_len, top_len;
} pp_target_t;

typedef struct {
  int valid, states[32]; /* 0 unset, 1 allow, 2 block/invalid, 3 pending */
  unsigned long long revision, session_revision;
} pp_policy_t;
void shim_pp_policy_read(const pp_target_t*, unsigned long long, pp_policy_t*);
int shim_pp_policy_mode(const pp_target_t*, unsigned long long, int,
    cef_content_setting_types_t);
int shim_pp_shadow_capture(const pp_target_t*);
int shim_pp_shadow_reconcile(uint64_t epoch);
void shim_pp_shadow_end(uint64_t epoch, uint64_t profile, int all);
int shim_pp_effect_reserve(const pp_target_t*,unsigned long long);
void shim_pp_effect_end(uint64_t epoch,uint64_t profile,int all);
int shim_pp_effect_release(uint64_t epoch,unsigned long long,uint64_t browser,uint64_t profile);

int shim_pp_target_fill(pp_target_t*, cef_browser_t*, int, int, uint32_t, const cef_string_t*);
void shim_pp_target_retain(pp_target_t* out, const pp_target_t* source);
void shim_pp_target_release(pp_target_t*);
int shim_pp_context_equal(cef_request_context_t*, cef_request_context_t*);
int shim_pp_kind(int media, int bit, cef_content_setting_types_t* type, const char** pref);
int shim_pp_settle(const pp_target_t*, unsigned long long, int cause, int mode);
int shim_pp_embargo_clear(cef_request_context_t*, const unsigned short*, int);
int shim_pp_apply_one(cef_request_context_t*, const unsigned short*, int,
    const unsigned short*, int, cef_content_setting_types_t, int);
int shim_pp_origin_equal(const unsigned short*, int, const unsigned short*, int);
int shim_pp_once_add(const pp_target_t*, unsigned long long);
int shim_pp_once_has_request(unsigned long long);
int shim_pp_once_holds(const pp_target_t*, cef_content_setting_types_t);
void shim_pp_once_forget(cef_request_context_t*, const unsigned short*, int,
    cef_content_setting_types_t);
void shim_pp_once_end(int browser_id, int cause);
void shim_pp_once_profile_end(uint64_t epoch, uint64_t profile, int cause);
void shim_pp_once_shutdown(void);
void shim_page_permission_revoke_browser(int browser_id, int cause);
void shim_page_permission_profile_retiring(uint64_t epoch, uint64_t generation);
void shim_page_permission_shutdown(void);

#endif
