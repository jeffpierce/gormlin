/* What a popup frame's window procedure needs without the CEF SDK. */
#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include "shim_popup_frame_lifetime_windows.h"

typedef struct { const wchar_t* str; size_t length; } cef_string_t;
enum { SHIM_SECURE_CAPTURE_POPUP_WINDOW = 3, FRAME_FIT_TRIES = 100 };

pending_frame_t g_frames[FRAME_PENDING_MAX];
static int is_protected, lost_calls, close_requests;

popup_frame_data_t* shim_popup_frame_data(HWND frame) { return (popup_frame_data_t*)GetWindowLongPtrW(frame, 0); }
void shim_popup_frame_data_attach(HWND frame, popup_frame_data_t* data) {
  data->frame = frame;
  SetWindowLongPtrW(frame, 0, (LONG_PTR)data);
}
void shim_popup_frame_data_retire(HWND frame, popup_frame_data_t* data) { (void)frame; (void)data; }
void shim_popup_frame_data_destroy_message(popup_frame_data_t* data) { (void)data; }
void shim_popup_frame_forget(HWND frame) { (void)frame; }
int shim_popup_frame_fit_child(HWND frame) { (void)frame; return 1; }
static void destroy_native_frame(HWND frame) { DestroyWindow(frame); }
int shim_resize_message(HWND w, UINT m, WPARAM p) { (void)w; (void)m; (void)p; return 0; }
int shim_profile_show_allowed(uint64_t profile) { (void)profile; return 1; }
int shim_popup_frame_close_requested(void* frame, int may) { (void)frame; close_requests += may; return 1; }
/* The forced close fails: the popup stays open. */
int shim_popup_capture_lost(int id) { (void)id; lost_calls++; return 0; }
int shim_secure_capture_hwnd_gate(HWND w, int h, int id, int s) { (void)w; (void)h; (void)id; (void)s; return is_protected; }
void shim_secure_surface_receipt(char* s, char* c, char* e, uint64_t g, int id, int err) {
  (void)s; (void)c; (void)e; (void)g; (void)id; (void)err;
}
