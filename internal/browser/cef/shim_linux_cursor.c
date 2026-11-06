//go:build linux

#include "shim_linux_private.h"
#include "shim_display_loader.h"
#include <math.h>
#include <stdio.h>

extern int shim_utf16_to_utf8(const unsigned short*, int, char*, int);

const char* shim_linux_cursor_stage = "none";
#define CURSOR_FAIL(s) (shim_linux_cursor_stage = (s))

static int label_utf8(shim_linux_native_t* state, char** text, int* bytes) {
  if (state->label_len < 0 || state->label_len > (INT_MAX - 1) / 4) return 0;
  size_t capacity = (size_t)state->label_len * 4 + 1;
  char* out = (char*)malloc(capacity);
  if (!out) return 0;
  int length = shim_utf16_to_utf8(state->label, state->label_len,
                                  out, (int)capacity);
  if (length < 0) { free(out); return 0; }
  out[length] = 0;
  *text = out; *bytes = length;
  return 1;
}

static int cursor_blue(Display* dpy, shim_linux_native_t* state,
                       Colormap colormap) {
  XColor color;
  color.red = 24 * 257; color.green = 77 * 257; color.blue = 185 * 257;
  color.flags = DoRed | DoGreen | DoBlue;
  if (!XAllocColor(dpy, colormap, &color)) return 0;
  state->cursor_blue = color.pixel;
  state->cursor_colormap = colormap;
  state->cursor_color_ready = 1;
  return 1;
}

static int fit_label(XFontSet fonts, char** text, int* bytes, int width) {
  int current = Xutf8TextEscapement(fonts, *text, *bytes);
  if (current <= width) return 1;
  static const char ellipsis[] = "\xe2\x80\xa6";
  size_t cap = (size_t)*bytes + sizeof(ellipsis);
  char* clipped = (char*)malloc(cap);
  if (!clipped) return 0;
  int* boundaries = NULL, count = 0;
  if (!shim_linux_utf8_boundaries(*text, *bytes, &boundaries, &count)) {
    free(clipped); return 0;
  }
  int low = 0, high = count;
  while (low < high) {
    int mid = low + (high - low + 1) / 2;
    int prefix = boundaries[mid];
    memcpy(clipped, *text, (size_t)prefix);
    memcpy(clipped + prefix, ellipsis, sizeof(ellipsis));
    if (Xutf8TextEscapement(fonts, clipped, prefix + 3) <= width) low = mid;
    else high = mid - 1;
  }
  int prefix = boundaries[low];
  memcpy(clipped, *text, (size_t)prefix);
  memcpy(clipped + prefix, ellipsis, sizeof(ellipsis));
  free(boundaries); free(*text); *text = clipped; *bytes = prefix + 3;
  return 1;
}

static void add_arrow(Region region, int x, int y, int unit) {
  XPoint points[7] = {
    {(short)x, (short)y}, {(short)x, (short)(y + unit * 6)},
    {(short)(x + unit * 2), (short)(y + unit * 4)},
    {(short)(x + unit * 4), (short)(y + unit * 6)},
    {(short)(x + unit * 5), (short)(y + unit * 5)},
    {(short)(x + unit * 3), (short)(y + unit * 3)},
    {(short)(x + unit * 6), (short)(y + unit * 3)}
  };
  Region arrow = XPolygonRegion(points, 7, WindingRule);
  XUnionRegion(region, arrow, region);
  XDestroyRegion(arrow);
}

static int make_layout(Display* dpy, shim_linux_native_t* state,
                       XFontSet* fonts_out, char** text_out, int* bytes_out,
                       Region* visible_out, int* left_out, int* top_out,
                       unsigned int* width_out, unsigned int* height_out,
                       int* unit_out, int* text_width_out) {
  char* text = NULL; int bytes = 0;
  if (!label_utf8(state, &text, &bytes)) { CURSOR_FAIL("label_encode"); return 0; }
  float scale = 1.0f;
  cef_display_t* display = p_cef_display_get_primary ?
      p_cef_display_get_primary() : NULL;
  if (display) {
    float observed = display->get_device_scale_factor(display);
    if (isfinite(observed) && observed > 0) scale = observed;
    display->base.release(&display->base);
  }
  int unit = (int)(4 * scale + 0.5f);
  if (unit < 2) unit = 2;
  int font_size = (int)(14 * scale + 0.5f);
  if (font_size < 1) font_size = 1;
  /* X core fonts rarely include a semibold face (xfonts-base has only medium and bold), and XCreateFontSet returns NULL
   * when no font matches, so the badge asks for semibold first and falls back through bold, medium and any font. */
  char pattern[384];
  snprintf(pattern, sizeof(pattern),
      "-*-*-semibold-r-normal--%d-*-*-*-*-*-*-*,-*-*-bold-r-normal--%d-*-*-*-*-*-*-*,"
      "-*-*-medium-r-normal--%d-*-*-*-*-*-*-*,-*-*-*-r-normal--%d-*-*-*-*-*-*-*,*",
      font_size, font_size, font_size, font_size);
  char** missing = NULL; int missing_count = 0; char* default_string = NULL;
  XFontSet fonts = XCreateFontSet(dpy,
      pattern, &missing,
      &missing_count, &default_string);
  if (missing) XFreeStringList(missing);
  if (!fonts) { CURSOR_FAIL("font_set_unavailable"); free(text); return 0; }
  XRectangle ink, logical;
  Xutf8TextExtents(fonts, text, bytes, &ink, &logical);
  int text_width = logical.width > 0 ? logical.width : 1;
  if (text_width > INT_MAX - 16) text_width = INT_MAX - 16;
  int text_height = logical.height > 0 ? logical.height : font_size;
  int px = state->target_x < 0 ? 0 : state->target_x;
  int py = state->target_y < 0 ? 0 : state->target_y;
  if (px >= state->width) px = state->width - 1;
  if (py >= state->height) py = state->height - 1;
  if (px > SHRT_MAX - unit * 6 || py > SHRT_MAX - unit * 6) {
    XFreeFontSet(dpy, fonts); free(text); return 0;
  }
  int badge_width = text_width + unit * 4;
  if (badge_width > state->width) badge_width = state->width;
  if (badge_width < text_width + unit * 4 &&
      !fit_label(fonts, &text, &bytes, badge_width - unit * 4)) {
    XFreeFontSet(dpy, fonts); free(text); return 0;
  }
  Xutf8TextExtents(fonts, text, bytes, &ink, &logical);
  text_width = logical.width > 0 ? logical.width : 1;
  int badge_height = text_height + unit * 2;
  if (badge_height > state->height) badge_height = state->height;
  int badge_x = px + unit * 7, badge_y = py + unit * 3;
  if (badge_x + badge_width > state->width) badge_x = state->width - badge_width;
  if (badge_y + badge_height > state->height) badge_y = state->height - badge_height;
  if (badge_x < 0) badge_x = 0;
  if (badge_y < 0) badge_y = 0;
  if (badge_x > SHRT_MAX || badge_y > SHRT_MAX) {
    XFreeFontSet(dpy, fonts); free(text); return 0;
  }

  Region visible = XCreateRegion();
  if (!visible) { XFreeFontSet(dpy, fonts); free(text); return 0; }
  add_arrow(visible, px, py, unit);
  XRectangle badge = {(short)badge_x, (short)badge_y,
      (unsigned short)badge_width, (unsigned short)badge_height};
  Region badge_region = XCreateRegion();
  if (!badge_region) {
    XDestroyRegion(visible); XFreeFontSet(dpy, fonts); free(text); return 0;
  }
  XUnionRectWithRegion(&badge, badge_region, badge_region);
  XUnionRegion(visible, badge_region, visible);
  XDestroyRegion(badge_region);
  Region page = XCreateRegion();
  if (!page) {
    XDestroyRegion(visible); XFreeFontSet(dpy, fonts); free(text); return 0;
  }
  XRectangle bounds = {0, 0, (unsigned short)state->width,
                       (unsigned short)state->height};
  XUnionRectWithRegion(&bounds, page, page);
  XIntersectRegion(visible, page, visible);
  for (int i = 0; i < state->occlusion_count; ++i) {
    Region hole = XCreateRegion();
    if (!hole || !shim_linux_occlusion_region(hole, &state->occlusions[i],
                                               state->width, state->height)) {
      if (hole) XDestroyRegion(hole);
      XDestroyRegion(page); XDestroyRegion(visible);
      XFreeFontSet(dpy, fonts); free(text); return 0;
    }
    XSubtractRegion(visible, hole, visible);
    XDestroyRegion(hole);
  }
  XDestroyRegion(page);
  XRectangle extent;
  XClipBox(visible, &extent);
  if (!extent.width || !extent.height) {
    CURSOR_FAIL("visible_extent_empty");
    XDestroyRegion(visible); XFreeFontSet(dpy, fonts); free(text); return 0;
  }
  *fonts_out = fonts; *text_out = text; *bytes_out = bytes;
  *visible_out = visible; *left_out = extent.x; *top_out = extent.y;
  *width_out = extent.width; *height_out = extent.height;
  *unit_out = unit; *text_width_out = text_width;
  return 1;
}

void shim_linux_cursor_destroy(Display* dpy, shim_linux_native_t* state) {
  if (state->cursor) XDestroyWindow(dpy, state->cursor);
  if (state->cursor_backing) XFreePixmap(dpy, state->cursor_backing);
  state->cursor = 0; state->cursor_backing = 0;
}

int shim_linux_cursor_create(Display* dpy, Window parent,
                             shim_linux_native_t* state) {
  XFontSet fonts = NULL; char* text = NULL; int bytes = 0;
  Region visible = NULL; int left = 0, top = 0, unit = 4, text_width = 0;
  unsigned int width = 0, height = 0;
  if (!make_layout(dpy, state, &fonts, &text, &bytes, &visible,
                   &left, &top, &width, &height, &unit, &text_width)) return 0;
  long long window_x = (long long)state->x + left;
  long long window_y = (long long)state->y + top;
  shim_linux_cursor_stage = "none";
  if (window_x < SHRT_MIN || window_x > SHRT_MAX ||
      window_y < SHRT_MIN || window_y > SHRT_MAX) {
    XFreeFontSet(dpy, fonts); free(text); XDestroyRegion(visible); return 0;
  }
  int screen = DefaultScreen(dpy);
  state->cursor = XCreateSimpleWindow(dpy, parent,
      (int)window_x, (int)window_y, width, height, 0,
      BlackPixel(dpy, screen), BlackPixel(dpy, screen));
  if (!state->cursor) { CURSOR_FAIL("cursor_window_create"); goto fail; }
  XWindowAttributes cursor_attributes;
  if (!XGetWindowAttributes(dpy, state->cursor, &cursor_attributes)) goto fail;
  Colormap colormap = cursor_attributes.colormap ? cursor_attributes.colormap :
      DefaultColormap(dpy, screen);
  state->cursor_backing = XCreatePixmap(dpy, state->cursor, width, height,
                                        (unsigned int)cursor_attributes.depth);
  if (!state->cursor_backing) goto fail;
  XSetWindowBackgroundPixmap(dpy, state->cursor, state->cursor_backing);
  XSetWindowAttributes attributes; memset(&attributes, 0, sizeof(attributes));
  attributes.event_mask = NoEventMask;
  XChangeWindowAttributes(dpy, state->cursor, CWEventMask, &attributes);
  GC gc = XCreateGC(dpy, state->cursor_backing, 0, NULL);
  if (!gc) goto fail;
  if (!state->cursor_color_ready && !cursor_blue(dpy, state, colormap)) {
    XFreeGC(dpy, gc); goto fail;
  }
  unsigned long blue = state->cursor_blue;
  unsigned long white = WhitePixel(dpy, screen);
  XSetForeground(dpy, gc, BlackPixel(dpy, screen));
  XFillRectangle(dpy, state->cursor_backing, gc, 0, 0, width, height);
  XSetForeground(dpy, gc, blue);
  int px = state->target_x < 0 ? 0 : state->target_x;
  int py = state->target_y < 0 ? 0 : state->target_y;
  if (px >= state->width) px = state->width - 1;
  if (py >= state->height) py = state->height - 1;
  XPoint arrow[7] = {
    {(short)(px-left), (short)(py-top)},
    {(short)(px-left), (short)(py+unit*6-top)},
    {(short)(px+unit*2-left), (short)(py+unit*4-top)},
    {(short)(px+unit*4-left), (short)(py+unit*6-top)},
    {(short)(px+unit*5-left), (short)(py+unit*5-top)},
    {(short)(px+unit*3-left), (short)(py+unit*3-top)},
    {(short)(px+unit*6-left), (short)(py+unit*3-top)}
  };
  XFillPolygon(dpy, state->cursor_backing, gc, arrow, 7, WindingRule, CoordModeOrigin);
  XSetForeground(dpy, gc, white);
  XSetLineAttributes(dpy, gc, unit / 4 > 0 ? unit / 4 : 1,
                     LineSolid, CapRound, JoinRound);
  XDrawLines(dpy, state->cursor_backing, gc, arrow, 7, CoordModeOrigin);
  XDrawLine(dpy, state->cursor_backing, gc, arrow[6].x, arrow[6].y,
            arrow[0].x, arrow[0].y);
  int badge_x = state->target_x + unit * 7;
  int badge_y = state->target_y + unit * 3;
  int badge_width = text_width + unit * 4;
  if (badge_width > state->width) badge_width = state->width;
  int logical_height = 14;
  XRectangle ink, logical;
  Xutf8TextExtents(fonts, text, bytes, &ink, &logical);
  if (logical.height > 0) logical_height = logical.height;
  int bh = logical_height + unit * 2;
  if (bh > state->height) bh = state->height;
  if (badge_x + badge_width > state->width) badge_x = state->width - badge_width;
  if (badge_y + bh > state->height) badge_y = state->height - bh;
  if (badge_x < 0) badge_x = 0; if (badge_y < 0) badge_y = 0;
  XSetForeground(dpy, gc, blue);
  XFillRectangle(dpy, state->cursor_backing, gc, badge_x-left, badge_y-top,
                 (unsigned int)badge_width, (unsigned int)bh);
  XSetForeground(dpy, gc, white);
  Xutf8DrawString(dpy, state->cursor_backing, fonts, gc,
      badge_x-left+unit*2, badge_y-top+unit-logical.y, text, bytes);
  XFreeGC(dpy, gc);
  Region empty = XCreateRegion();
  XShapeCombineRegion(dpy, state->cursor, ShapeInput, 0, 0, empty, ShapeSet);
  XDestroyRegion(empty);
  XOffsetRegion(visible, -left, -top);
  XShapeCombineRegion(dpy, state->cursor, ShapeBounding, 0, 0, visible, ShapeSet);
  XClearWindow(dpy, state->cursor);
  XMapRaised(dpy, state->cursor);
  state->cursor_anchor_x = px - left;
  state->cursor_anchor_y = py - top;
  XFreeFontSet(dpy, fonts); free(text); XDestroyRegion(visible);
  XFlush(dpy);
  return 1;
fail:
  shim_linux_cursor_destroy(dpy, state);
  XFreeFontSet(dpy, fonts); free(text); XDestroyRegion(visible);
  return 0;
}

int shim_linux_cursor_move(Display* dpy, shim_linux_native_t* state,
                           int x, int y) {
  if (!state->active || !state->cursor) return 1;
  Window parent = (Window)(uintptr_t)shim_views_window_handle();
  shim_linux_native_t next = *state;
  next.cursor = 0; next.cursor_backing = 0;
  next.target_x = x; next.target_y = y;
  if (!shim_linux_cursor_create(dpy, parent, &next)) return 0;
  Window old_cursor = state->cursor; Pixmap old_backing = state->cursor_backing;
  state->cursor = next.cursor; state->cursor_backing = next.cursor_backing;
  state->target_x = x; state->target_y = y;
  state->cursor_anchor_x = next.cursor_anchor_x;
  state->cursor_anchor_y = next.cursor_anchor_y;
  if (old_cursor) XDestroyWindow(dpy, old_cursor);
  if (old_backing) XFreePixmap(dpy, old_backing);
  if (!state->visible) XUnmapWindow(dpy, state->cursor);
  XFlush(dpy);
  return 1;
}
