//go:build windows && cgo

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <ole2.h>
#include <stdio.h>
#include <stdlib.h>
#include <wchar.h>
#include <string.h>
#include "native_win.h"

static void cu_copy(char *dst, size_t cap, const char *src) {
    if (!cap) return;
    strncpy(dst, src ? src : "", cap - 1); dst[cap - 1] = 0;
}
static void cu_utf8(char *dst, size_t cap, const WCHAR *src, int *truncated) {
    if (!cap) return;
    dst[0] = 0;
    if (!src) return;
    size_t in=0,out=0;
    while(src[in]&&in<16384){
        WCHAR pair[2]={src[in],0};int units=1;
        if(src[in]>=0xd800&&src[in]<=0xdbff&&src[in+1]>=0xdc00&&src[in+1]<=0xdfff){pair[1]=src[in+1];units=2;}
        char encoded[4];int bytes=WideCharToMultiByte(CP_UTF8,0,pair,units,encoded,sizeof(encoded),NULL,NULL);
        if(bytes<=0){encoded[0]='?';bytes=1;}
        if(out+(size_t)bytes>=cap){if(truncated)*truncated=1;break;}
        memcpy(dst+out,encoded,(size_t)bytes);out+=(size_t)bytes;in+=(size_t)units;
    }
    if(src[in]&&truncated)*truncated=1;
    dst[out]=0;
}
static uint64_t cu_created(DWORD pid) {
    FILETIME c, e, k, u; HANDLE p = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid);
    if (!p) return 0;
    BOOL ok = GetProcessTimes(p, &c, &e, &k, &u); CloseHandle(p);
    return ok ? (((uint64_t)c.dwHighDateTime << 32) | c.dwLowDateTime) : 0;
}
static int cu_indicator(HWND h) { WCHAR name[128]={0}; GetClassNameW(h,name,128); return wcscmp(name,L"GormlinComputerUseIndicatorV1")==0; }
static int cu_untitled_title(HWND h,WCHAR *title,size_t cap) {
    WCHAR name[128]={0};
    if(!GetClassNameW(h,name,(int)(sizeof(name)/sizeof(name[0]))))wcscpy(name,L"window");
    int written=swprintf(title,cap,L"[%ls]",name);
    if(written<0||(size_t)written>=cap){title[cap-1]=0;return 1;}
    return 1;
}
static void cu_bounds(HWND h, CUWindow *w) {
    RECT r = {0}; GetWindowRect(h, &r);
    w->x=r.left; w->y=r.top; w->width=r.right-r.left; w->height=r.bottom-r.top;
}
static int cu_fill(HWND h, CUWindow *w) {
    DWORD pid=0; DWORD threadID=GetWindowThreadProcessId(h,&pid); if (!pid||!threadID) return 0;
    uint64_t created=cu_created(pid); if (!created) return 0;
    WCHAR title[CU_NAME]={0}; int titleLength=GetWindowTextLengthW(h); GetWindowTextW(h,title,CU_NAME);
    if(!title[0])cu_untitled_title(h,title,CU_NAME);
    char path[CU_NAME]=""; DWORD n=CU_NAME;
    HANDLE p=OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION,FALSE,pid);
    if (p) { QueryFullProcessImageNameA(p,0,path,&n); CloseHandle(p); }
    char id[CU_ID]; snprintf(id,sizeof(id),"%llu:%lu:%016llx",(unsigned long long)(uintptr_t)h,(unsigned long)pid,(unsigned long long)created);
    cu_copy(w->id,sizeof(w->id),id); cu_utf8(w->title,sizeof(w->title),title,&w->text_truncated);
    if(titleLength>=CU_NAME)w->text_truncated=1;
    cu_copy(w->app,sizeof(w->app),path);
    cu_copy(w->state,sizeof(w->state),IsIconic(h)?"minimized":IsZoomed(h)?"maximized":"normal");
    w->pid=pid; cu_bounds(h,w); return 1;
}
int cu_init(void) {
    typedef BOOL (WINAPI *SetAwarenessFn)(HANDLE);
    typedef HANDLE (WINAPI *GetContextFn)(void);
    typedef int (WINAPI *GetAwarenessFn)(HANDLE);
    HMODULE user=GetModuleHandleW(L"user32.dll");
    SetAwarenessFn set=(SetAwarenessFn)GetProcAddress(user,"SetProcessDpiAwarenessContext");
    if(!set) return (int)E_NOTIMPL;
    if(!set((HANDLE)(LONG_PTR)-4)) {
        GetContextFn getContext=(GetContextFn)GetProcAddress(user,"GetThreadDpiAwarenessContext");
        GetAwarenessFn getAwareness=(GetAwarenessFn)GetProcAddress(user,"GetAwarenessFromDpiAwarenessContext");
        if(!getContext||!getAwareness||getAwareness(getContext())!=2) return (int)HRESULT_FROM_WIN32(GetLastError());
    }
    return (int)CoInitializeEx(NULL, COINIT_MULTITHREADED);
}
void cu_uninit(void) { CoUninitialize(); }
int cu_input_desktop_available(void) {
    HDESK desktop=OpenInputDesktop(0,FALSE,DESKTOP_READOBJECTS);
    if(!desktop) return 0;
    WCHAR name[256]={0}; DWORD needed=0;
    BOOL ok=GetUserObjectInformationW(desktop,UOI_NAME,name,sizeof(name),&needed);
    CloseDesktop(desktop);
    return ok && wcscmp(name,L"Default")==0;
}
int cu_validate_window(const char *id, CUWindow *out) {
    unsigned long long raw=0, created=0; unsigned long pid=0; char tail=0;
    if (!id || sscanf(id,"%llu:%lu:%llx%c",&raw,&pid,&created,&tail)!=3 || !raw || !pid || !created) return 0;
    HWND h=(HWND)(uintptr_t)raw; DWORD current=0; GetWindowThreadProcessId(h,&current);
    if (!IsWindow(h) || cu_indicator(h) || current!=pid || cu_created(current)!=created) return 0;
    return cu_fill(h,out) && strcmp(out->id,id)==0;
}
int cu_foreground_window(CUWindow *out) {
    if(!out)return 0;
    HWND foreground=GetForegroundWindow();
    memset(out,0,sizeof(*out));
    return foreground&&IsWindow(foreground)&&cu_fill(foreground,out);
}
typedef struct { CUWindow *out; int cap; int count; int truncated; } CUEnum;
static BOOL CALLBACK cu_enum(HWND h, LPARAM lp) {
    CUEnum *s=(CUEnum*)lp; if (s->count>=s->cap) {s->truncated=1;return FALSE;}
    if (!IsWindowVisible(h) || cu_indicator(h)) return TRUE;
    CUWindow w={0}; if (!cu_fill(h,&w) || w.width<=0 || w.height<=0) return TRUE;
    if (!w.title[0]) return TRUE;
    s->out[s->count++]=w; return TRUE;
}
int cu_windows(CUWindow *out,int cap,int *count,int *truncated) {
    if (!out || cap<=0 || !count || !truncated) return 0;
    CUEnum state={out,cap,0,0}; EnumWindows(cu_enum,(LPARAM)&state); *count=state.count; *truncated=state.truncated; return 1;
}
void cu_free(void *p) { free(p); }
