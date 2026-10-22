#ifndef GORMLIN_SHIM_PRESENTATION_API_H
#define GORMLIN_SHIM_PRESENTATION_API_H

#include "shim.h"

/* CEF-free presentation calls used by the Go message pump. Keep private CEF
 * structures and Go callback declarations out of exported cgo preambles. */
int shim_mac_content_is_handle(int handle);
int shim_mac_content_show(int handle, int visible);

#endif
