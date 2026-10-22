//go:build windows

#include "shim_internal.h"
#include "shim_owner_private.h"

HFONT shim_owner_font(UINT dpi) {
  return CreateFontW(-MulDiv(14,dpi,96),0,0,0,FW_SEMIBOLD,0,0,0,
      DEFAULT_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,DEFAULT_QUALITY,
      DEFAULT_PITCH,L"Segoe UI");
}

/* The window region is exactly the pointer plus label. This ordinary child
 * window requires no layered-child compatibility manifest or color key. */
int shim_owner_shape(owner_window_t* s, int width, int height) {
  typedef UINT (WINAPI *get_dpi_t)(HWND);
  get_dpi_t get_dpi = (get_dpi_t)GetProcAddress(GetModuleHandleW(L"user32.dll"), "GetDpiForWindow");
  UINT dpi = get_dpi != NULL ? get_dpi(s->browser) : 96;
  if (dpi == 0) dpi = 96;
  if (s->layout_ready && s->width == width && s->height == height &&
      s->layout_x == s->x && s->layout_y == s->y && s->dpi == dpi) return 1;
  int unit = MulDiv(4,dpi,96);
  if (unit < 2) unit = 2;
  int x = s->x < 0 ? 0 : (s->x >= width ? width - 1 : s->x);
  int y = s->y < 0 ? 0 : (s->y >= height ? height - 1 : s->y);
  POINT arrow[] = {{x,y},{x,y+unit*6},{x+unit*2,y+unit*4},
      {x+unit*4,y+unit*6},{x+unit*5,y+unit*5},
      {x+unit*3,y+unit*3},{x+unit*6,y+unit*3}};
  memcpy(s->arrow,arrow,sizeof(arrow));
  SetLastError(0);
  HDC dc = GetDC(s->browser);
  if (dc == NULL) return shim_owner_fail("cursor_measure_dc");
  HFONT font = shim_owner_font(dpi);
  if (font == NULL) {
    shim_owner_fail("cursor_font");
    ReleaseDC(s->browser,dc);
    return 0;
  }
  HGDIOBJ old = SelectObject(dc,font);
  RECT text = {0,0,0,0};
  DrawTextW(dc,s->label,-1,&text,DT_CALCRECT|DT_SINGLELINE|DT_NOPREFIX);
  SelectObject(dc,old);
  DeleteObject(font);
  ReleaseDC(s->browser,dc);
  int bw = text.right + unit*4, bh = text.bottom + unit*2;
  int left = x + unit*7, top = y + unit*3;
  if (left + bw > width) left = width - bw;
  if (top + bh > height) top = height - bh;
  if (left < 0) left = 0;
  if (top < 0) top = 0;
  s->badge = (RECT){left,top,left+bw,top+bh};
  SetLastError(0);
  HRGN region = CreatePolygonRgn(arrow,7,WINDING);
  HRGN badge = CreateRectRgn(left,top,left+bw,top+bh);
  HRGN clip = CreateRectRgn(0,0,width,height);
  int ok = region != NULL && badge != NULL && clip != NULL;
  if (ok) ok = CombineRgn(region,region,badge,RGN_OR) != ERROR;
  if (ok) ok = CombineRgn(region,region,clip,RGN_AND) != ERROR;
  if (!ok) shim_owner_fail("cursor_region_build");
  if (badge != NULL) DeleteObject(badge);
  if (clip != NULL) DeleteObject(clip);
  if (!ok) { if (region != NULL) DeleteObject(region); return 0; }
  SetLastError(0);
  if (!SetWindowRgn(s->overlay,region,TRUE)) {
    shim_owner_fail("cursor_region_apply");
    DeleteObject(region);
    return 0;
  }
  /* SetWindowRgn transfers region ownership only on success. */
  s->width=width; s->height=height; s->dpi=dpi; s->unit=unit;
  s->layout_x=s->x; s->layout_y=s->y; s->layout_ready=1;
  return 1;
}

void shim_owner_paint(HWND hwnd, owner_window_t* s) {
  PAINTSTRUCT ps;
  HDC dc = BeginPaint(hwnd,&ps);
  s->paint_count++;
  s->paint_clip_type = GetClipBox(dc,&s->paint_clip);
  if (s->active && s->layout_ready) {
    HPEN pen = CreatePen(PS_SOLID,s->unit / 2,RGB(255,255,255));
    HBRUSH fill = CreateSolidBrush(RGB(24,77,185));
    HGDIOBJ oldpen = SelectObject(dc,pen), oldfill = SelectObject(dc,fill);
    FillRect(dc,&s->badge,fill);
    Polygon(dc,s->arrow,7);
    HFONT font = shim_owner_font(s->dpi);
    HGDIOBJ oldfont = SelectObject(dc,font);
    RECT text = s->badge;
    text.left += s->unit*2;
    SetBkMode(dc,TRANSPARENT);
    SetTextColor(dc,RGB(255,255,255));
    DrawTextW(dc,s->label,-1,&text,DT_SINGLELINE|DT_VCENTER|DT_NOPREFIX|DT_END_ELLIPSIS);
    SelectObject(dc,oldfont);
    SelectObject(dc,oldpen);
    SelectObject(dc,oldfill);
    DeleteObject(font);
    DeleteObject(pen);
    DeleteObject(fill);
  }
  EndPaint(hwnd,&ps);
}
