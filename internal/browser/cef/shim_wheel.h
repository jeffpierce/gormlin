#ifndef CEF_SHIM_WHEEL_H
#define CEF_SHIM_WHEEL_H

/* Host-injected wheel dispatch status and its readback. CEF-free plain C so
 * Go can read it. 0 means one wheel event was handed to Chromium. Every
 * nonzero status means NOTHING was dispatched: no CEF call, no NSEvent, and
 * no DOM/JS scroll fallback (trust contract G1 refuse visibly, G2 no
 * fallback). Go maps each status to a named error (wheel_dispatch.go). */
enum {
  SHIM_WHEEL_OK = 0,
  SHIM_WHEEL_NO_CONTENT = 1,          /* no live content record or page NSView */
  SHIM_WHEEL_NOT_MAIN_THREAD = 2,     /* AppKit work off the main thread */
  SHIM_WHEEL_VIEW_NOT_FOUND = 3,      /* no connected RenderWidgetHostViewCocoa */
  SHIM_WHEEL_VIEW_AMBIGUOUS = 4,      /* >1 connected, not exactly one unhidden */
  SHIM_WHEEL_EVENT_BUILD_FAILED = 5,  /* CGEvent/NSEvent build or field readback */
  SHIM_WHEEL_LOCATION_MISMATCH = 6,   /* NSEvent locationInWindow != target */
  SHIM_WHEEL_DISABLED = 7,            /* darwin mechanism switch says refuse */
  SHIM_WHEEL_TAB_HIDDEN = 8           /* sole connected widget is hidden */
};

/* Which mechanism produced the status. */
enum {
  SHIM_WHEEL_MECH_CEF_HOST = 1,          /* cef send_mouse_wheel_event (Win/Linux) */
  SHIM_WHEEL_MECH_COCOA_SCROLLWHEEL = 2, /* -[RenderWidgetHostViewCocoa scrollWheel:] */
  SHIM_WHEEL_MECH_REFUSE = 3             /* macOS: always refuse, never dispatch */
};

/* Observation of one dispatch attempt. Doubles are AppKit points (DIP).
 * detail is a static ASCII literal naming the exact failed check ("none" on
 * success); it is never freed and never carries page content. */
typedef struct shim_wheel_report_t {
  int status, mechanism;
  int candidates, connected, unhidden; /* RWHV Cocoa views under the page */
  int chosen_hidden, has_window, event_has_window;
  double view_width, view_height;      /* chosen RWHV frame size */
  double window_x, window_y;           /* target in window-base coordinates */
  double event_x, event_y;             /* built NSEvent locationInWindow */
  long long point_delta_x, point_delta_y; /* CGEvent PointDeltaAxis2/Axis1 */
  const char* detail;
} shim_wheel_report_t;

#if defined(__APPLE__)
/* macOS windowed content wheel (shim_content_wheel_darwin.m). Main thread. */
int shim_mac_content_wheel(int handle, int x, int y, int delta_x, int delta_y,
                           shim_wheel_report_t* out);
/* The one connected RenderWidgetHostViewCocoa under a page's NSView, or a
 * SHIM_WHEEL_* refusal with out->detail naming the check. Main thread. */
int shim_mac_widget_view(void* page_view, void** chosen_view, shim_wheel_report_t* out);
/* macOS windowed content key stroke (shim_content_key_darwin.m): one key down
 * and up carrying 1-2 UTF-16 units of text, or Return. NULL when Chromium took
 * the stroke; otherwise a static ASCII name of the refusal, nothing typed. */
const char* shim_mac_content_key(int handle, const unsigned short* units, int len,
                                 int is_return);
#endif

#endif
