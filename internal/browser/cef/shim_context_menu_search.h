#ifndef GORMLIN_SHIM_CONTEXT_MENU_SEARCH_H_
#define GORMLIN_SHIM_CONTEXT_MENU_SEARCH_H_

#include "include/capi/cef_context_menu_handler_capi.h"

/* Room for the label's own words, 50 characters of selection with every '&'
 * doubled, an ellipsis and the closing quote. */
#define SHIM_SEARCH_LABEL_CAPACITY 192

/* Writes the page menu's "Search the web for “selection”" label into label
 * and returns its length in UTF-16 units, or 0 when the selection has no
 * visible characters (then the menu gets no search item). */
int shim_context_menu_search_label(cef_context_menu_params_t* params,
                                   unsigned short* label, int capacity);

#endif
