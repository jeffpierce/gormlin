//go:build windows

#include "shim_internal.h"
#include "shim_page_close_destroy_windows.h"

#define ASK_MAX SHIM_PAGE_CLOSE_ASK_MAX
enum { EV_WINDOW_DESTROYED = 5, EV_DESTROY_PENDING = 15 };

typedef struct {
  int handle, close_event, at_shell_notice, reported_failure;
  uint64_t browser_key, window_token;
  HWND hwnd;
} page_asked_t;

static page_asked_t g_asked[ASK_MAX];
extern void goCefPageCloseObservation(int event, int handle, int detail, unsigned int win32_error);

static page_asked_t* find_asked(int handle, uint64_t key) {
  for (int i = 0; i < ASK_MAX; i++)
    if (g_asked[i].handle == handle && g_asked[i].browser_key == key) return &g_asked[i];
  return NULL;
}

static void retire_asked(page_asked_t* ask) {
  if (ask != NULL) memset(ask, 0, sizeof(*ask));
}

static void retire_after_witness(int handle, uint64_t key) {
  if (!shim_page_close_destroy_handle_pending(handle, key))
    goCefPageCloseObservation(EV_WINDOW_DESTROYED, handle, 1, 0);
  shim_page_close_destroy_retired(handle, key);
}

int shim_page_close_destroy_ask(int handle, HWND hwnd) {
  uint64_t key = shim_lifecycle_creation_key(handle);
  shim_lifecycle_browser_t* owner = shim_lifecycle_find(key);
  if (key == 0 || owner == NULL || owner->handle != handle || owner->window_token == 0 || hwnd == NULL)
    return 0;
  page_asked_t* ask = find_asked(handle, key);
  if (ask != NULL) return ask->hwnd == hwnd;
  if (shim_lifecycle_window_state(owner->window_token, (uintptr_t)hwnd) != 1) return 0;
  for (int i = 0; i < ASK_MAX; i++) {
    ask = &g_asked[i];
    if (ask->handle != 0) continue;
    ask->handle = handle;
    ask->browser_key = key;
    ask->window_token = owner->window_token;
    ask->hwnd = hwnd;
    return 1;
  }
  return 0;
}

int shim_page_close_destroy_asked(int handle, uint64_t key) {
  return find_asked(handle, key) != NULL;
}

int shim_page_close_destroy_asked_at(int index, int* handle, uint64_t* key, int* close_event) {
  page_asked_t* ask;
  if (index < 0 || index >= ASK_MAX || handle == NULL || key == NULL || close_event == NULL) return 0;
  ask = &g_asked[index];
  if (ask->handle == 0) return 0;
  *handle = ask->handle;
  *key = ask->browser_key;
  *close_event = ask->close_event;
  return 1;
}

void shim_page_close_owner_finish(int handle, HWND hwnd, int event, int at_shell_notice) {
  uint64_t key = shim_lifecycle_creation_key(handle);
  page_asked_t* ask = find_asked(handle, key);
  if (ask == NULL && shim_page_close_destroy_ask(handle, hwnd)) ask = find_asked(handle, key);
  if (ask == NULL) {
    goCefPageCloseObservation(EV_DESTROY_PENDING, handle, 3, ERROR_INVALID_WINDOW_HANDLE);
    return;
  }
  if (hwnd != NULL && hwnd != ask->hwnd) {
    if (!ask->reported_failure) {
      ask->reported_failure = 1;
      goCefPageCloseObservation(EV_DESTROY_PENDING, handle, 3, ERROR_INVALID_WINDOW_HANDLE);
    }
    return;
  }
  int state = shim_lifecycle_window_state(ask->window_token, (uintptr_t)ask->hwnd);
  if (state == 0) {
    retire_after_witness(handle, key);
    return;
  }
  if (state != 1) {
    if (!ask->reported_failure) {
      ask->reported_failure = 1;
      goCefPageCloseObservation(EV_DESTROY_PENDING, handle, 3, ERROR_INVALID_WINDOW_HANDLE);
    }
    return;
  }
  if (ask->close_event == 0) {
    ask->close_event = event;
    ask->at_shell_notice = at_shell_notice;
  }
  shim_page_close_destroy_finish(handle, key, ask->window_token, ask->hwnd,
      ask->close_event, ask->at_shell_notice);
}

void shim_page_close_destroy_retry_asked(int handle, uint64_t key) {
  page_asked_t* ask = find_asked(handle, key);
  if (ask == NULL || ask->close_event == 0) return;
  int state = shim_lifecycle_window_state(ask->window_token, (uintptr_t)ask->hwnd);
  if (state == 0) {
    retire_after_witness(handle, key);
    return;
  }
  if (state != 1) {
    if (!ask->reported_failure) {
      ask->reported_failure = 1;
      goCefPageCloseObservation(EV_DESTROY_PENDING, handle, 3, ERROR_INVALID_WINDOW_HANDLE);
    }
    return;
  }
  shim_page_close_destroy_finish(handle, key, ask->window_token, ask->hwnd,
      ask->close_event, ask->at_shell_notice);
}

void shim_page_close_destroy_retired(int handle, uint64_t key) {
  retire_asked(find_asked(handle, key));
  if (shim_lifecycle_creation_key(handle) == key) shim_owner_forget(handle);
}

void shim_page_close_owner_stay(int handle, uint64_t key) {
  retire_asked(find_asked(handle, key));
}

int shim_page_close_destroy_any(void) {
  if (shim_page_close_destroy_records_any()) return 1;
  for (int i = 0; i < ASK_MAX; i++) if (g_asked[i].handle != 0) return 1;
  return 0;
}

void shim_page_close_retry_destroy_pending(void) {
  shim_page_close_destroy_retry_records();
  for (int i = 0; i < ASK_MAX; i++) {
    page_asked_t* ask = &g_asked[i];
    if (ask->handle != 0 && ask->close_event != 0 &&
        !shim_page_close_destroy_handle_pending(ask->handle, ask->browser_key))
      shim_page_close_destroy_retry_asked(ask->handle, ask->browser_key);
  }
}
