#ifndef GORMLIN_SHIM_MAC_INWINDOW_PROBE_H
#define GORMLIN_SHIM_MAC_INWINDOW_PROBE_H

#include "shim_internal.h"

/* Spike: one Chrome-style page view inside the shell's own NSWindow.
 * Enabled only when GORMLIN_SPIKE_INWINDOW_URL names the page to load. */
int shim_mac_inwindow_probe_enabled(void);
/* Before the shell view: the Chrome-style view must reach the widget first. */
int shim_mac_inwindow_probe_attach(cef_window_t* window);
/* After the shell view: puts the page above the shell in z-order. */
void shim_mac_inwindow_probe_raise(cef_window_t* window);
/* Stage rect for a tab; returns 1 when the probe owns the stage. */
int shim_mac_inwindow_probe_take(int handle, int x, int y, int w, int h, int want);

#endif
