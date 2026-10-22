#ifndef CEF_SHIM_CONTEXT_MENU_MAC_H
#define CEF_SHIM_CONTEXT_MENU_MAC_H

#include "include/capi/cef_browser_capi.h"
#include "include/capi/cef_context_menu_handler_capi.h"
#include "include/capi/cef_menu_model_capi.h"

/* Returns 1 only after AppKit presented the shared CEF command model.
 * On setup failure CEF may present that same model itself. */
int shim_context_menu_mac_present(cef_browser_t* browser,
                                  cef_context_menu_params_t* params,
                                  cef_menu_model_t* model,
                                  int* selected, int* high_contrast,
                                  int* fallback);

#endif
