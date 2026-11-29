#ifndef SHIM_OWNER_PRIVATE_H
#define SHIM_OWNER_PRIVATE_H

typedef struct {
  HWND browser, overlay;
  int handle; /* the slot this state belongs to; set each time an agent takes input */
  int active, x, y;
  /* Where the overlay was last placed in screen coordinates, so the follow timer
   * re-places it only when the window under it moved, resized or minimized. */
  RECT placed;
  int placed_shown;
  wchar_t* label;
  size_t label_len;
  POINT arrow[7];
  RECT badge;
  UINT dpi;
  int unit, width, height, layout_x, layout_y, layout_ready;
  unsigned long paint_count;
  int paint_clip_type;
  RECT paint_clip;
  shim_occlusion_rect_t* occlusions;
  int occlusion_count;
  shim_occlusion_rect_t* pending_occlusions;
  int pending_occlusion_count, pending_occlusion_update;
} owner_window_t;

owner_window_t* shim_owner_slot(int handle);
void shim_owner_paint(HWND hwnd, owner_window_t* state);
HFONT shim_owner_font(UINT dpi);
int shim_owner_shape(owner_window_t* state, int width, int height);
int shim_owner_fail(const char* stage);
int shim_owner_occlusion_prepare(int handle, const shim_occlusion_rect_t* rects, int count);
void shim_owner_occlusion_commit(int handle);
void shim_owner_occlusion_cancel(int handle);
#endif
