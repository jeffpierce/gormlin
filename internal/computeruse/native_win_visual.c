//go:build windows && cgo

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdlib.h>
#include <string.h>
#include "native_win.h"
#ifndef PW_RENDERFULLCONTENT
#define PW_RENDERFULLCONTENT 0x00000002
#endif

static void cu_visual_error(char *out,size_t n,const char *s){if(n){strncpy(out,s,n-1);out[n-1]=0;}}
int cu_screenshot(const char *id,unsigned char **pixels,int *width,int *height,CUWindow *window,char *cause,size_t cap){
    if(!cu_validate_window(id,window)){cu_visual_error(cause,cap,"window_stale_or_invalid");return 0;}
    HWND h=(HWND)(uintptr_t)_strtoui64(id,NULL,10);RECT r={0};if(!GetWindowRect(h,&r)){cu_visual_error(cause,cap,"window_bounds_unavailable");return 0;}
    CUWindow current={0};if(!cu_validate_window(id,&current)){cu_visual_error(cause,cap,"window_stale_or_invalid");return 0;}
    int w=r.right-r.left,hh=r.bottom-r.top;if(w<1||hh<1||w>16384||hh>16384||(uint64_t)w*(uint64_t)hh>16777216){cu_visual_error(cause,cap,"window_size_out_of_range");return 0;}
    HDC screen=GetDC(NULL);if(!screen){cu_visual_error(cause,cap,"screenshot_bitmap_failed");return 0;}
    HDC mem=CreateCompatibleDC(screen);HBITMAP bmp=CreateCompatibleBitmap(screen,w,hh);if(!mem||!bmp){if(bmp)DeleteObject(bmp);if(mem)DeleteDC(mem);ReleaseDC(NULL,screen);cu_visual_error(cause,cap,"screenshot_bitmap_failed");return 0;}
    HGDIOBJ old=SelectObject(mem,bmp);BOOL drawn=PrintWindow(h,mem,PW_RENDERFULLCONTENT);if(!drawn){HDC src=GetWindowDC(h);if(src){drawn=BitBlt(mem,0,0,w,hh,src,0,0,SRCCOPY);ReleaseDC(h,src);}}
    size_t bytes=(size_t)w*(size_t)hh*4;unsigned char *data=(unsigned char*)malloc(bytes);BITMAPINFO bi={0};bi.bmiHeader.biSize=sizeof(BITMAPINFOHEADER);bi.bmiHeader.biWidth=w;bi.bmiHeader.biHeight=-hh;bi.bmiHeader.biPlanes=1;bi.bmiHeader.biBitCount=32;bi.bmiHeader.biCompression=BI_RGB;
    SelectObject(mem,old);int got=data?GetDIBits(mem,bmp,0,(UINT)hh,data,&bi,DIB_RGB_COLORS):0;DeleteObject(bmp);DeleteDC(mem);ReleaseDC(NULL,screen);
    if(!drawn||got!=hh){free(data);cu_visual_error(cause,cap,"screenshot_capture_failed");return 0;}*pixels=data;*width=w;*height=hh;return 1;
}
