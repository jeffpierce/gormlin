#include "shim_views_private.h"
#include <stdint.h>

static int clamp_coordinate(int value, int minimum, int maximum) {
  if (value < minimum) return minimum;
  if (value > maximum) return maximum;
  return value;
}

static int coordinate_from_wide(int64_t value) {
  if (value > INT32_MAX) return INT32_MAX;
  if (value < INT32_MIN) return INT32_MIN;
  return (int)value;
}

void shim_views_clamp_initial_bounds(cef_rect_t* bounds) {
  cef_point_t center;
  cef_display_t* display;
  cef_rect_t work;
  int max_x, max_y;
  int64_t center_x, center_y;
  if (bounds == NULL || bounds->width <= 0 || bounds->height <= 0) return;
  if (p_cef_display_get_nearest_point == NULL || p_cef_display_get_primary == NULL) return;
  center_x = (int64_t)bounds->x + bounds->width / 2;
  center_y = (int64_t)bounds->y + bounds->height / 2;
  center.x = coordinate_from_wide(center_x);
  center.y = coordinate_from_wide(center_y);
  display = p_cef_display_get_nearest_point(&center, 0);
  if (display == NULL) display = p_cef_display_get_primary();
  if (display == NULL) return;
  work = display->get_work_area(display);
  display->base.release(&display->base);
  if (work.width <= 0 || work.height <= 0) return;
  if (bounds->width > work.width) bounds->width = work.width;
  if (bounds->height > work.height) bounds->height = work.height;
  max_x = coordinate_from_wide((int64_t)work.x + work.width - bounds->width);
  max_y = coordinate_from_wide((int64_t)work.y + work.height - bounds->height);
  bounds->x = clamp_coordinate(bounds->x, work.x, max_x);
  bounds->y = clamp_coordinate(bounds->y, work.y, max_y);
}
