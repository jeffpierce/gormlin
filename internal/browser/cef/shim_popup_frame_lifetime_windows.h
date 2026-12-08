#ifndef GORMLIN_SHIM_POPUP_FRAME_LIFETIME_WINDOWS_H
#define GORMLIN_SHIM_POPUP_FRAME_LIFETIME_WINDOWS_H

#define FRAME_PENDING_MAX 16
#define WM_POPUP_FRAME_DESTROY (WM_APP + 0x47)

typedef struct pending_frame {
  HWND frame;
  int opener_id, opener_handle, popup_id;
  uint64_t window_token;
  unsigned long long seq; /* compatibility projection only */
} pending_frame_t;

typedef struct popup_frame_data {
  struct popup_frame_data* next;
  LONG refs;
  HWND frame;
  uint64_t window_token;
  int pending_index, opener_handle, popup_id, browser_id;
  int destroy_pending, destroy_posted;
  /* While shim_popup_frame_show runs, a capture-protection loss reported by
   * the frame's own messages is recorded here and handled by the show, which
   * then reports the popup refused, instead of retiring it from inside the
   * show call. */
  int showing, capture_lost;
} popup_frame_data_t;

extern pending_frame_t g_frames[FRAME_PENDING_MAX];

popup_frame_data_t* shim_popup_frame_data_create(uint64_t token, int pending_index,
    int opener_handle, int popup_id);
void shim_popup_frame_data_release(popup_frame_data_t* data);
popup_frame_data_t* shim_popup_frame_data(HWND frame);
void shim_popup_frame_data_attach(HWND frame, popup_frame_data_t* data);
void shim_popup_frame_data_retire(HWND frame, popup_frame_data_t* data);
void shim_popup_frame_data_destroy_pending(popup_frame_data_t* data);
void shim_popup_frame_data_destroy_posted(popup_frame_data_t* data);
void shim_popup_frame_data_destroy_message(popup_frame_data_t* data);
void shim_popup_frame_retry_destroy_pending(void);
void shim_popup_frame_forget(HWND frame);
void shim_popup_frame_forget_token(uint64_t token);
int shim_popup_frame_pending(int opener_id, int popup_id);

#endif
