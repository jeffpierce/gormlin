#ifndef GORMLIN_SHIM_MAC_MIRROR_H
#define GORMLIN_SHIM_MAC_MIRROR_H

/* One shareable Gormlin window on macOS (project lead, 2026-11-04 14:40; shape B,
 * 2026-11-06 12:39). Each Chrome-style page keeps its own child NSWindow,
 * which is NSWindowSharingNone while the shell window shows a live mirror of
 * it, so a screen-share picker lists one Gormlin window and a share of it
 * shows Chat and the page. Main thread only. Objective-C only. */
#import <AppKit/AppKit.h>
#include "shim_presentation_mac.h"

/* Mirror lifecycle (shim_mac_mirror_darwin.m). update runs on every refresh
 * of a shown page: attach, retarget, geometry, mask. release runs when the
 * page is hidden, closed or forgotten. A page that cannot be mirrored keeps a
 * shareable window (today's behaviour) and says why in a receipt. */
void shim_mac_mirror_update(shim_mac_content_t* r);
void shim_mac_mirror_release(shim_mac_content_t* r, const char* why);
void shim_mac_mirror_shell_destroyed(void);

/* DIAGNOSTIC PROBE ONLY (gormlin_bugs:467, goal eade7ea5): the file
 * ~/.gormlin/mac-mirror-probe selects the mirror variant for a test launch.
 * -1 no file (mirror as the build defaults), 0 "base" (mirror on as shipped on
 * the line), 1 "c1" (mirror on, normal page windows stay shareable), 2 "c2"
 * (mirror on, 16 ms refresh with a forced Core Animation flush). Read once. */
int shim_mac_mirror_probe_mode(void);

/* Core Animation remote layers (shim_mac_layer_host_darwin.m, the only file
 * that touches the private CALayerHost class). page_context returns the
 * CAContext id of the page's compositor output in page_window, or 0 with
 * *cause naming why. create returns a retained host layer showing context, or
 * nil. context reads a host's id; set_context changes it. */
uint32_t shim_mac_layer_host_page_context(NSWindow* page_window, const char** cause);
void shim_mac_layer_host_describe(NSWindow* page_window, char* buf, size_t n);
CALayer* shim_mac_layer_host_create(uint32_t context, const char** cause);
uint32_t shim_mac_layer_host_context(CALayer* host);
void shim_mac_layer_host_set_context(CALayer* host, uint32_t context);

/* 1 when --debug (or a live edit) selects the browser module
 * (mac_page_window_darwin.go): per-change receipts are built only then. */
extern int goCefBrowserDebugEnabled(void);

#endif
