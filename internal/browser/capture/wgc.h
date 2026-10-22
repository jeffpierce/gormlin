#ifndef GORMLIN_WGC_H
#define GORMLIN_WGC_H
#include <stdint.h>

typedef struct { int32_t left,top,right,bottom; } wgc_rect;
typedef struct {
 wgc_rect child,frame,window,dwm,crop;
 uint32_t dpi;
 int frame_kind;
} wgc_geometry;
typedef struct {
 unsigned char* pixels;
 int width,height;
 uint64_t child,shell;
 uint32_t owner_pid;
 wgc_geometry before,after;
 int64_t frame_time;
 int64_t session_start;
 int cursor_excluded;
 int driver_type;
 int32_t hardware_device_hr;
 char stage[64];
 int32_t hr;
} wgc_result;
int wgc_capture(uint64_t child,uint32_t owner_pid,wgc_result* out);
void wgc_free(wgc_result* out);
#endif
