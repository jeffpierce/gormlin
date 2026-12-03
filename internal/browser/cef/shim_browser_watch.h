#ifndef GORMLIN_SHIM_BROWSER_WATCH_H
#define GORMLIN_SHIM_BROWSER_WATCH_H

#include "include/capi/cef_browser_capi.h"

/* Closed-browser watch (Windows; shim_browser_watch.c, gormlin_bugs:591).
 * shim_table_free hands over the slot's own browser reference; the watch
 * reports when nothing else holds that browser any more and frees it. */
void shim_browser_watch_closed(int handle, int browser_id, cef_browser_t* browser);
/* Host loop, a few times a second: probe every watched browser. */
void shim_browser_watch_tick(void);
/* Shutdown, before cef_shutdown: release every watched reference. */
void shim_browser_watch_flush(void);
/* Witness: 0 never watched, 1 watching (still referenced elsewhere),
 * 2 freed, 3 still referenced at the deadline, 4 released at shutdown. */
int shim_browser_watch_outcome(int handle);

#endif
