#ifndef CEF_SHIM_EXT_UNINSTALL_H
#define CEF_SHIM_EXT_UNINSTALL_H

enum {
  SHIM_EXT_UNINSTALL_ANCHOR_FAILED = 1,
  SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE = 2,
};

typedef struct {
  int anchor_failure;
  unsigned long long child;
  int x, y;
  int browser_id;
  int dark;
  int restore_failed;
  unsigned int popup_count;
  int popup_snapshot_overflow;
  unsigned long long popups[128];
  /* The one confirmation identified after the click: recorded once, then the
   * only window observed or closed. Settled stops any further discovery. */
  unsigned long long dialog;
  unsigned long dialog_thread;
  unsigned int dialog_candidates;
  int dialog_settled;
} shim_ext_uninstall_t;

const char* shim_ext_uninstall_begin(int handle, unsigned long long owner,
    shim_ext_uninstall_t* state);
void shim_ext_uninstall_snapshot_popups(unsigned long long owner, shim_ext_uninstall_t* state);
/* 1 shown, 0 not shown, -1 more than one candidate (identity ambiguous). */
int shim_ext_uninstall_dialog_shown(unsigned long long owner, shim_ext_uninstall_t* state);
int shim_ext_uninstall_close_dialog(unsigned long long owner, shim_ext_uninstall_t* state);
int shim_ext_uninstall_park(shim_ext_uninstall_t* state);
int shim_ext_uninstall_owner_visible(unsigned long long owner);
void shim_ext_uninstall_end(int handle, shim_ext_uninstall_t* state);

#endif
