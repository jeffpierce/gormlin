//go:build darwin

#include "shim_presentation_mac.h"
#include "shim_views_private.h"

/* Page windows close before the shell window that parents them. Called on the
 * CEF thread. */
int shim_mac_close_rank(int handle) {
  if (shim_table_get(handle) == NULL) return -1;
  if (shim_mac_content_is_handle(handle)) return 0;
  if (handle == g_shell_handle) return 1;
  return -1;
}

/* Page windows close through window->close() and can_close, so CEF may always
 * proceed here; the shell keeps its own authorized close. */
int CEF_CALLBACK shim_on_do_close(cef_life_span_handler_t* self, cef_browser_t* browser) {
  (void)self; (void)browser;
  return 0;
}
