//go:build windows || darwin || linux

#include "shim_internal.h"

/* CEF reports this before OnLoadStart and after LoadError/LoadEnd, including
 * precommit failures and cancellations. Pack the three native booleans into
 * aux so the existing Go event ABI stays bounded and body-free. */
void CEF_CALLBACK shim_on_loading_state_change(cef_load_handler_t* self,
                                               cef_browser_t* browser,
                                               int is_loading,
                                               int can_go_back,
                                               int can_go_forward) {
  (void)self;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (handle == 0) return;
  int flags = (is_loading ? 1 : 0) | (can_go_back ? 2 : 0) |
              (can_go_forward ? 4 : 0);
  shim_emit_event(handle, SHIM_EV_LOADING_STATE, NULL, flags);
}
