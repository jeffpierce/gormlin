//go:build windows
#include "shim_internal.h"
#include "shim_secure_capture.h"
#include <commctrl.h>

static LRESULT CALLBACK child_window(HWND hwnd,UINT msg,WPARAM wp,LPARAM lp,
 UINT_PTR id,DWORD_PTR token) {
 if(msg!=WM_NCDESTROY)return DefSubclassProc(hwnd,msg,wp,lp);
 RemoveWindowSubclass(hwnd,child_window,id);
 LRESULT result=DefSubclassProc(hwnd,msg,wp,lp);
 shim_lifecycle_window_retire((uint64_t)token);return result;
}
void shim_lifecycle_bind_browser_window(shim_lifecycle_browser_t* entry) {
 if(!entry || !entry->browser)return;
 if(entry->window_bound && (!entry->root_window_token || entry->root_window_bound))return;
 cef_browser_host_t* host=entry->browser->get_host(entry->browser);if(!host)return;
 HWND hwnd=(HWND)host->get_window_handle(host);host->base.release(&host->base);
 if(!hwnd)return;
 if(entry->window_token && !entry->window_bound){
  shim_lifecycle_window_bind(entry->window_token,(uintptr_t)hwnd);
  if(SetWindowSubclass(hwnd,child_window,(UINT_PTR)entry->window_token,(DWORD_PTR)entry->window_token))entry->window_bound=1;
  else shim_lifecycle_window_destroy_failed(entry->window_token);
 }
 if(entry->root_window_token && !entry->root_window_bound){
  HWND root=GetAncestor(hwnd,GA_ROOT);
  // A tab's shell is never a non-shell close obligation. Native/default
  // popup roots must have their own exact destruction witness.
  if(!root || root==(HWND)(uintptr_t)shim_views_window_handle())return;
  shim_lifecycle_window_bind(entry->root_window_token,(uintptr_t)root);
  if(SetWindowSubclass(root,child_window,(UINT_PTR)entry->root_window_token,(DWORD_PTR)entry->root_window_token))entry->root_window_bound=1;
  else shim_lifecycle_window_destroy_failed(entry->root_window_token);
  if(entry->secure_devtools_hold){
   // A secure page's DevTools window (created hidden, shim_lifecycle_client.c):
   // shown once its exclusion reads back; otherwise it stays hidden and is
   // closed, and Go tells the operator why (goCefSecureCaptureDecide).
   entry->secure_devtools_hold=0;
   int id=entry->browser->get_identifier(entry->browser);
   if(shim_secure_capture_hwnd_gate(root,entry->secure_devtools_opener,id,SHIM_SECURE_CAPTURE_DEVTOOLS_WINDOW)){
    if(shim_profile_show_allowed(entry->profile)){ShowWindow(root,SW_SHOWNORMAL);SetForegroundWindow(root);shim_lifecycle_presented(entry->browser);}
   }else{
    ShowWindow(root,SW_HIDE);
    shim_lifecycle_close(entry->token,0,SHIM_LIFECYCLE_CLOSE_CAPTURE_LOST);
   }
  }
 }
}
