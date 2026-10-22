#ifndef CEF_SHIM_SLOT_STATE_H
#define CEF_SHIM_SLOT_STATE_H

/* Browser lifetimes are UI-thread-owned stable allocations. Positive handles
 * are opaque signed-int32 identities, never array indices and never reused.
 * Lookup returns live records during ordered retirement; shim_table_get
 * excludes retiring records. Never retain a slot pointer across a callback
 * that can retire that lifetime. Iterate by handle and re-lookup each record. */
typedef struct shim_slot_t {
  int handle, browser_id, context_kind, retiring;
  cef_browser_t* browser; /* owned ref, released by shim_table_free */
  cef_browser_view_t* view;
  struct _cef_overlay_controller_t* overlay;
  cef_registration_t* ax_registration;
  void* owner_state;       /* platform-native owner state */
  struct shim_mac_content_t* mac_content;
  int zoom_observed;
  double zoom_observed_level;
  unsigned long long zoom_epoch;
  struct shim_slot_t* next; /* table-private; use handle iteration */
} shim_slot_t;

shim_slot_t* shim_slot_get(int handle);
int shim_table_next(int after_handle); /* smallest live handle greater than after */
const char* shim_creation_error(void);
void shim_creation_begin(void);
int shim_creation_fail(const char* cause); /* stores literal cause, returns 0 */
/* Set only around synchronous browser creation so on_after_created can
 * associate that callback with the requested handle. */
extern int g_pending_handle;
int shim_table_alloc(void); /* unique handle, or 0 with exact creation cause */
void shim_table_free(int handle);
void shim_ax_retire(int handle);
cef_browser_t* shim_table_get(int handle); /* NULL for invalid/closed handle */
int shim_table_find_by_browser_id(int browser_id); /* handle, or 0 */

#endif
