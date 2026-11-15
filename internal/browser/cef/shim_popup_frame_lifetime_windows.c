//go:build windows

#include "shim_internal.h"
#include "shim_popup_frame_lifetime_windows.h"

pending_frame_t g_frames[FRAME_PENDING_MAX];
static popup_frame_data_t* frame_data_list;
extern void goCefPopupWindowClose(int opener_handle, int browser_id, int outcome);

popup_frame_data_t* shim_popup_frame_data_create(uint64_t token, int pending_index,
    int opener_handle, int popup_id) {
  popup_frame_data_t* data = (popup_frame_data_t*)calloc(1, sizeof(*data));
  if (data == NULL) return NULL;
  data->refs = 1;
  data->window_token = token;
  data->pending_index = pending_index;
  data->opener_handle = opener_handle;
  data->popup_id = popup_id;
  data->browser_id = -1;
  data->next = frame_data_list;
  frame_data_list = data;
  return data;
}

void shim_popup_frame_data_release(popup_frame_data_t* data) {
  if (data == NULL || InterlockedDecrement(&data->refs) != 0) return;
  popup_frame_data_t** at = &frame_data_list;
  while (*at != NULL && *at != data) at = &(*at)->next;
  if (*at == data) *at = data->next;
  free(data);
}

popup_frame_data_t* shim_popup_frame_data(HWND frame) {
  return (popup_frame_data_t*)GetWindowLongPtrW(frame, 0);
}

void shim_popup_frame_data_attach(HWND frame, popup_frame_data_t* data) {
  InterlockedIncrement(&data->refs);
  data->frame = frame;
  SetWindowLongPtrW(frame, 0, (LONG_PTR)data); /* separate from GWLP_USERDATA's timer count */
  shim_lifecycle_window_bind(data->window_token, (uintptr_t)frame);
}

void shim_popup_frame_data_destroy_pending(popup_frame_data_t* data) {
  if (data == NULL) return;
  data->destroy_pending = 1;
  data->destroy_posted = 0;
  shim_lifecycle_window_destroy_failed(data->window_token);
}

void shim_popup_frame_data_destroy_posted(popup_frame_data_t* data) {
  if (data == NULL) return;
  data->destroy_pending = 0;
  data->destroy_posted = 1;
}

void shim_popup_frame_data_destroy_message(popup_frame_data_t* data) {
  if (data != NULL) data->destroy_posted = 0;
}

void shim_popup_frame_retry_destroy_pending(void) {
  for (popup_frame_data_t* data = frame_data_list; data != NULL; data = data->next) {
    if (!data->destroy_pending || data->frame == NULL || !IsWindow(data->frame)) continue;
    if (PostMessageW(data->frame, WM_POPUP_FRAME_DESTROY, 0, 0)) {
      shim_popup_frame_data_destroy_posted(data);
      continue;
    }
    shim_popup_frame_data_destroy_pending(data);
    goCefPopupWindowClose(data->opener_handle, data->browser_id, 5);
  }
}

void shim_popup_frame_data_retire(HWND frame, popup_frame_data_t* data) {
  SetWindowLongPtrW(frame, 0, 0);
  if (data != NULL) {
    shim_lifecycle_window_retire(data->window_token);
    shim_popup_frame_data_release(data);
  }
}

void shim_popup_frame_forget(HWND frame) {
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].frame == frame) memset(&g_frames[i], 0, sizeof(g_frames[i]));
}

void shim_popup_frame_forget_token(uint64_t token) {
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].window_token == token) memset(&g_frames[i], 0, sizeof(g_frames[i]));
}

unsigned long long shim_popup_frame_oldest(int opener_id) {
  unsigned long long oldest = 0;
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].window_token != 0 && g_frames[i].opener_id == opener_id &&
        (oldest == 0 || g_frames[i].seq < oldest))
      oldest = g_frames[i].seq;
  return oldest;
}

int shim_popup_frame_pending(int opener_id, int popup_id) {
  if (popup_id < 0) return 0;
  for (int i = 0; i < FRAME_PENDING_MAX; i++)
    if (g_frames[i].window_token != 0 && g_frames[i].opener_id == opener_id &&
        g_frames[i].popup_id == popup_id) return 1;
  return 0;
}
