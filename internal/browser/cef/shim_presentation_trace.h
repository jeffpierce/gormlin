#ifndef SHIM_PRESENTATION_TRACE_H
#define SHIM_PRESENTATION_TRACE_H

enum {
  SHIM_PRESENTATION_WINDOW_ACTIVATED = 1,
  SHIM_PRESENTATION_POPUP_CLOSED,
  SHIM_PRESENTATION_NAVIGATION_COMMIT,
  SHIM_PRESENTATION_PAGE_CLOSED
};

#if defined(_WIN32)
#include <windows.h>
#include <stdint.h>

typedef struct {
  const char* step;
  uintptr_t hwnd;
  DWORD error;
} shim_presentation_failure_t;

typedef struct {
  int count;
  shim_presentation_failure_t entries[32];
} shim_presentation_failures_t;

typedef struct {
  uintptr_t hwnd;
  WCHAR class_name[256];
} shim_presentation_identity_t;

typedef struct {
  uintptr_t hwnd;
  int window_ok, client_ok, style_ok, visible, iconic, region_type;
  RECT window, client, region;
  LONG_PTR style;
} shim_presentation_window_t;

typedef struct {
  shim_presentation_window_t page, shell, shell_renderer;
  shim_presentation_identity_t previous, next;
  shim_presentation_failures_t failures;
} shim_presentation_snapshot_t;

enum { SHIM_HIT_OTHER, SHIM_HIT_SHELL, SHIM_HIT_PAGE };

typedef struct {
  shim_presentation_identity_t window, root;
  int role, page_handle;
} shim_presentation_hit_t;

typedef struct {
  shim_presentation_hit_t receiver, point_hit;
  shim_presentation_failures_t failures;
} shim_presentation_click_t;

void shim_read_presentation(int handle, shim_presentation_snapshot_t* out);
int shim_presentation_client_point(POINT* point, shim_presentation_failures_t* failures);
void shim_read_presentation_click(uintptr_t recipient, POINT point, shim_presentation_click_t* out);

extern void goCefPresentationClick(uintptr_t recipient, long x, long y, unsigned int message);
extern void goCefPresentationEvent(int event, int handle);
void shim_report_presentation_failure(int handle, const char* step, HWND hwnd);
#define shim_presentation_event(event, handle) goCefPresentationEvent(event, handle)
#else
static inline void shim_presentation_event(int event, int handle) {
  (void)event;
  (void)handle;
}
#endif
#endif
