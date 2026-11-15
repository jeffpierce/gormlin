#ifndef GORMLIN_SHIM_LINUX_LIFECYCLE_WINDOWS_H
#define GORMLIN_SHIM_LINUX_LIFECYCLE_WINDOWS_H

#include <stdint.h>
#include <X11/Xlib.h>

/* Observe actual child-window destruction from a separate X11 client. Poll on
 * the CEF owner thread during the existing lifecycle drain, without pacing it. */
int shim_linux_lifecycle_windows_watch(Display* cef_display, Window window,
                                       uint64_t token);
void shim_linux_lifecycle_windows_poll(void);

#endif
