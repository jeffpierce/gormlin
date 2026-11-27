#ifndef GORMLIN_SHIM_PAGE_CANVAS_H
#define GORMLIN_SHIM_PAGE_CANVAS_H

/* The nearest opaque 8-bit sRGB color to --color-surface-base in
 * frontend/src/tokens/colors.css. TestPageCanvasMatchesFrontendPalette checks it. */
#define SHIM_PAGE_PALETTE_ARGB 0xFF090B0Fu

void shim_page_canvas_apply(cef_browser_t* browser, cef_frame_t* frame);
void shim_page_canvas_load_end(cef_browser_t* browser, cef_frame_t* frame);
void shim_page_canvas_retire(shim_slot_t* slot);

#endif
