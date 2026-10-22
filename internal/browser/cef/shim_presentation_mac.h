#ifndef GORMLIN_SHIM_PRESENTATION_MAC_H
#define GORMLIN_SHIM_PRESENTATION_MAC_H

#include "shim_internal.h"
#include "shim_presentation_api.h"

/* Darwin content presentation, CEF 126 native windowed embedding.
 * Every entry runs on CEF UI == AppKit main thread. No Go pointer is retained.
 * Registry incarnation + browser_id identifies one lifetime; deferred work
 * rechecks both. NSWindow/contentView are never replaced or reparented.
 * container owns the CEF page NSView and decorative cursor as subviews.
 * container is +1 owned by the registry; page/cursor are borrowed identities.
 * The record survives until on_before_close. do_close returns 1 for native
 * content and defers page detach until its callback unwinds. CEF's page-view
 * destruction triggers WindowDestroyed -> on_before_close. Never close the
 * containing NSWindow for a content tab, or release a slot before that event.
 * x/y/w/h and holes use shell/view DIP, top-left origin. Parent is unflipped
 * (CEF native GetScreenPoint already flips Y). Cursor uses page DIP. zoom is
 * applied shell zoom, backing scale is separately read from the native window.
 * Geometry/mask/hits update in one main-thread transaction. Hole overlap is
 * UNION, not even-odd XOR. No captured page pixels enter the mask.
 * Presentation failure does not refuse agent input; retry uses current state.
 */
typedef struct shim_mac_content_t {
  uint64_t incarnation, geometry_revision;
  int handle, browser_id, closing, detach_scheduled, detach_completed;
  void *container, *page, *cursor;
  int x, y, width, height, visible, owner_active, target_x, target_y;
  double zoom, backing_scale;
  shim_occlusion_rect_t* holes;
  int hole_count;
  unsigned short* label;
  int label_len;
  unsigned long paint_count;
  int presentation_ok, retry_scheduled, geometry_pending;
  int ever_shown; /* container un-hidden at least once (input preflight) */
  const char* failure;
} shim_mac_content_t;

/* Presentation failure notes reach Go diagnostics (module "browser") as WARN
 * receipts instead of NSLog. The prototype matches cgo's generated export
 * exactly (non-const char*); cause is a static string and is only read. */
enum {
  SHIM_MAC_NOTE_CURSOR_LABEL = 1,      /* owner label copy allocation failed */
  SHIM_MAC_NOTE_CURSOR_TARGET = 2,     /* cursor not presentable on input target */
  SHIM_MAC_NOTE_CURSOR_REFRESH = 3,    /* cursor not presentable on refresh */
  SHIM_MAC_NOTE_PRESENTATION_FAILED = 4,
  SHIM_MAC_NOTE_PRESENTATION_RECOVERED = 5
};
extern void goCefMacContentNote(int kind, int handle, int browser_id,
                                unsigned long long revision, char* cause);

shim_mac_content_t* shim_mac_content_get(int handle);
shim_mac_content_t* shim_mac_content_reserve(int handle);
void shim_mac_content_forget(int handle);
int shim_mac_content_create(int x, int y, int w, int h,
    const unsigned short* url, int len);
int shim_mac_content_set_bounds(int handle, int x, int y, int w, int h);
int shim_mac_content_set_holes(int handle, const shim_occlusion_rect_t*, int);
int shim_mac_content_apply(int handle, int x, int y, int w, int h,
    const shim_occlusion_rect_t*, int count, double zoom, int visible);
int shim_mac_content_refresh(shim_mac_content_t* record);
void shim_mac_content_retry(shim_mac_content_t* record);
int shim_mac_content_do_close(int handle);
void shim_mac_content_before_close(int handle);
void shim_mac_content_resume_close(int handle, int browser_id,
                                  uint64_t incarnation);
void shim_mac_content_observe_lifetime(shim_mac_content_t* record);
void shim_mac_content_close_all(void);
int shim_mac_content_visible(void);
int shim_mac_content_focused(void);
int shim_mac_content_set_owner(int handle, const unsigned short*, int);
int shim_mac_content_input_ready(int handle);
void shim_mac_content_target(int handle, int x, int y);
void shim_mac_content_focus_install(cef_client_t* client);
void shim_mac_content_input_install(void);
void shim_mac_content_input_remove(void);
int shim_mac_content_blocks_event(void* event);
void shim_mac_accessibility_enable(const char* source);
void shim_mac_accessibility_apply(cef_browser_t* browser);
double shim_mac_shell_zoom(void);
uint64_t shim_mac_shell_epoch(void);
void shim_mac_request_stage_rect(void);

/* Helper ownership: regions modifies only container.layer.mask and
 * backing_scale; no page/view relocation. Returns 0 with record->failure
 * naming its real cause; retry belongs to surface owner. hit takes top-left
 * local DIP and uses the SAME hole list. Cursor painter owns only its child
 * view, uses label/target/zoom, increments paint_count on actual draw, and
 * never changes owner_active/input eligibility. hide/remove is idempotent.
 * Helpers check main-thread record identity before touching AppKit. */
int shim_mac_regions_apply(shim_mac_content_t* record);
int shim_mac_regions_contains(shim_mac_content_t* record, double x, double y);
int shim_mac_cursor_present(shim_mac_content_t* record);
void shim_mac_cursor_remove(shim_mac_content_t* record);
void* shim_mac_surface_create(shim_mac_content_t* record, void* shell_view);

#endif
