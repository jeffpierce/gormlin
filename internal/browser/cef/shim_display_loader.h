#ifndef GORMLIN_SHIM_DISPLAY_LOADER_H
#define GORMLIN_SHIM_DISPLAY_LOADER_H

#include "include/capi/views/cef_display_capi.h"

typedef cef_display_t* (*fp_display_nearest_point_t)(const cef_point_t*, int);
typedef cef_display_t* (*fp_display_primary_t)(void);
extern fp_display_nearest_point_t p_cef_display_get_nearest_point;
extern fp_display_primary_t p_cef_display_get_primary;

#endif
