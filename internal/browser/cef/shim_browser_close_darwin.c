//go:build darwin

#include "shim_presentation_mac.h"
#include "shim_views_private.h"

/* Native content borrows its parent shell window. Retire every content
 * browser before authorizing shell destruction. Called on the CEF thread. */
int shim_mac_close_rank(int handle) {
  if (shim_table_get(handle) == NULL) return -1;
  if (shim_mac_content_is_handle(handle)) return 0;
  if (handle == g_shell_handle) return 1;
  return -1;
}

/* Views retains shell close; native content must detach only its own NSView. */
int CEF_CALLBACK shim_on_do_close(cef_life_span_handler_t* self, cef_browser_t* browser) {
  (void)self;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (shim_mac_content_is_handle(handle)) {
    shim_mac_content_t* record = shim_mac_content_get(handle);
    /* The first pass defers detach to the main queue. On the one resumed
     * pass, allow CEF to finish destroying its host view. */
    if (record && record->detach_completed) return 0;
    return shim_mac_content_do_close(handle);
  }
  return 0;
}
