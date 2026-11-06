#ifndef GORMLIN_SHIM_MAC_STAGE_PRIVATE_H
#define GORMLIN_SHIM_MAC_STAGE_PRIVATE_H

/* The shell stage (public half in shim_mac_page_window.h). State shared by
 * the moves (shim_mac_stage_host_darwin.m), the panel, layout and focus
 * (shim_mac_stage_panel_darwin.m), shell hit routing
 * (shim_mac_stage_hit_darwin.m), the Chrome UI watch and the window census.
 * Main thread only. Objective-C only. */
#import <AppKit/AppKit.h>
#include "shim_mac_page_window.h"
#include "include/capi/views/cef_box_layout_capi.h"

typedef struct {
  cef_panel_t* panel;         /* owned ref, child of the shell window */
  int handle;                 /* page on stage, 0 when none */
  uint64_t incarnation;
  shim_mac_page_window_t* pw; /* registry-checked before use */
  NSView* native;             /* retained: the page's NSView in the shell */
  cef_insets_t insets;
  int insets_valid;
  const char* disabled;       /* first refused step: own windows from then on */
  int probed_holes;           /* hole count at the last INFO hit probe */
} shim_mac_stage_t;

extern shim_mac_stage_t g_mac_stage;

/* 1 when --debug (or a live edit) selects the browser module
 * (mac_page_window_darwin.go): per-change receipts are built only then. */
extern int goCefBrowserDebugEnabled(void);

/* Receipt under cef.mac.page_window.<action>; r may be NULL (then handle).
 * A "warn:" detail is a WARN, a "debug:" detail a DEBUG line. */
void shim_mac_stage_note(const char* action, shim_mac_content_t* r, int handle,
                         const char* fmt, ...) __attribute__((format(printf, 4, 5)));
/* WARN receipt + NSLog; disables the stage for the rest of the session. */
void shim_mac_stage_refuse(shim_mac_content_t* r, const char* step, const char* cause);
NSWindow* shim_mac_stage_shell_window(void);
NSView* shim_mac_stage_shell_content(void);
void shim_mac_stage_frame_text(NSView* v, char* buf, size_t n);
int shim_mac_stage_panel_ensure(shim_mac_content_t* r);
int shim_mac_stage_layout(shim_mac_content_t* r, int force);
/* The staged page's own (ordered out) page window, or nil. */
NSWindow* shim_mac_stage_own_window(void);
/* Chrome UI windows (bubbles, dialogs, popups) seen while a page is on
 * stage, with the window they hang from (shim_mac_stage_watch_darwin.m). */
void shim_mac_stage_watch_install(void);

/* Hit routing (shim_mac_stage_hit_darwin.m). install gives the shell content
 * view the routing hitTest: once (1 = routing, else *cause). point_visible
 * takes a point in the staged NSView's coordinates. probe logs where AppKit
 * now sends a click inside the page, outside it and in each hole. */
int shim_mac_stage_hit_install(NSView* content, const char** cause);
int shim_mac_stage_point_visible(NSView* native, NSPoint point);
void shim_mac_stage_hit_probe(shim_mac_content_t* r, const char* when, int debug);

#endif
