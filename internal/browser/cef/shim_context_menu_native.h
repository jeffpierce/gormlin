#ifndef CEF_SHIM_CONTEXT_MENU_NATIVE_H
#define CEF_SHIM_CONTEXT_MENU_NATIVE_H

#include "include/capi/cef_browser_capi.h"
#include "include/capi/cef_context_menu_handler_capi.h"
#include "include/capi/cef_menu_model_capi.h"

typedef struct {
  int selected, dpi, high_contrast, draw_calls;
  int font_status, font_error, fallback;
  unsigned int drawn_background, requested_background;
} styled_menu_receipt_t;

/* Returns 1 after a styled popup ran, 0 before showing anything on a
 * diagnosed setup failure; CEF may then show its native popup. */
int shim_context_menu_styled(cef_browser_t* browser,
                             cef_context_menu_params_t* params,
                             cef_menu_model_t* model,
                             styled_menu_receipt_t* receipt);

#endif
