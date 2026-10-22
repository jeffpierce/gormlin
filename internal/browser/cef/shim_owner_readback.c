//go:build windows

#include "shim_internal.h"
#include "shim_owner_private.h"

static unsigned long long value(HWND hwnd) {
  return (unsigned long long)(ULONG_PTR)hwnd;
}

/* Diagnostic-only native readback. Never claims that a screenshot or the
 * operator observed the pointer just because a paint callback ran. */
int shim_owner_readback(int handle, shim_owner_readback_t* out) {
  owner_window_t* s = shim_owner_slot(handle);
  if (s == NULL || out == NULL) return 0;
  memset(out,0,sizeof(*out));
  out->browser = value(s->browser);
  out->overlay = value(s->overlay);
  out->active = s->active;
  out->target_x = s->x;
  out->target_y = s->y;
  out->paint_count = s->paint_count;
  out->paint_clip_type = s->paint_clip_type;
  out->paint_left = s->paint_clip.left;
  out->paint_top = s->paint_clip.top;
  out->paint_right = s->paint_clip.right;
  out->paint_bottom = s->paint_clip.bottom;
  if (IsWindow(s->browser)) {
    out->browser_visible = IsWindowVisible(s->browser);
    out->browser_enabled = IsWindowEnabled(s->browser);
    out->browser_prev = value(GetWindow(s->browser,GW_HWNDPREV));
  }
  if (IsWindow(s->overlay)) {
    out->parent = value(GetParent(s->overlay));
    out->overlay_visible = IsWindowVisible(s->overlay);
    out->overlay_prev = value(GetWindow(s->overlay,GW_HWNDPREV));
    RECT r;
    if (GetWindowRect(s->overlay,&r)) {
      out->x=r.left; out->y=r.top;
      out->width=r.right-r.left; out->height=r.bottom-r.top;
    }
    HRGN region = CreateRectRgn(0,0,0,0);
    if (region != NULL) {
      out->region_type=GetWindowRgn(s->overlay,region);
      if (GetRgnBox(region,&r) != ERROR) {
        out->region_left=r.left; out->region_top=r.top;
        out->region_right=r.right; out->region_bottom=r.bottom;
      }
      DeleteObject(region);
    }
  }
  return 1;
}
