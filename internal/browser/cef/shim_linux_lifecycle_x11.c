//go:build linux

#include "shim_internal.h"
#include "shim_linux_lifecycle_windows.h"
#include "shim_lifecycle_internal.h"

typedef struct lifecycle_x_window {
  struct lifecycle_x_window* next;
  Window window;
  uint64_t token;
  int destroyed, failed;
} lifecycle_x_window_t;

static Display* g_observer;
static lifecycle_x_window_t* g_windows;
static XErrorHandler g_previous_error_handler;

static int lifecycle_x_error(Display* display, XErrorEvent* event) {
  if (display == g_observer && event != NULL) {
    for (lifecycle_x_window_t* w = g_windows; w; w = w->next) {
      if (w->window != (Window)event->resourceid) continue;
      if (event->error_code == BadWindow) w->destroyed = 1;
      else w->failed = 1;
      return 0; /* This observer only issues XSelectInput requests. */
    }
  }
  return g_previous_error_handler
      ? g_previous_error_handler(display, event) : 0;
}

static void restore_error_handler(void) {
  XErrorHandler displaced = XSetErrorHandler(g_previous_error_handler);
  if (displaced != lifecycle_x_error) XSetErrorHandler(displaced);
}

static void close_if_idle(void) {
  if (g_windows || !g_observer) return;
  Display* display = g_observer;
  g_observer = NULL;
  XCloseDisplay(display);
  restore_error_handler();
}

static lifecycle_x_window_t* unlink_window(Window window) {
  lifecycle_x_window_t** at = &g_windows;
  while (*at) {
    lifecycle_x_window_t* w = *at;
    if (w->window == window) {
      *at = w->next;
      return w;
    }
    at = &w->next;
  }
  return NULL;
}

static lifecycle_x_window_t* unlink_record(lifecycle_x_window_t* target) {
  lifecycle_x_window_t** at = &g_windows;
  while (*at) {
    lifecycle_x_window_t* w = *at;
    if (w == target) {
      *at = w->next;
      return w;
    }
    at = &w->next;
  }
  return NULL;
}

void shim_linux_lifecycle_windows_poll(void) {
  if (!g_observer) return;
  while (XPending(g_observer) > 0) {
    XEvent event;
    XNextEvent(g_observer, &event);
    if (event.type == DestroyNotify) {
      lifecycle_x_window_t* w = unlink_window(event.xdestroywindow.window);
      if (w) {
        shim_lifecycle_window_retire(w->token);
        free(w);
      }
    }
  }
  close_if_idle();
}

int shim_linux_lifecycle_windows_watch(Display* cef_display, Window window,
                                       uint64_t token) {
  if (!cef_display || !window || !token) return 0;
  /* Drain any old XID's DestroyNotify before registering a possibly reused ID. */
  shim_linux_lifecycle_windows_poll();
  if (!g_observer) {
    const char* display_name = DisplayString(cef_display);
    if (!display_name) return 0;
    g_observer = XOpenDisplay(display_name);
    if (!g_observer) return 0;
    g_previous_error_handler = XSetErrorHandler(lifecycle_x_error);
  }
  lifecycle_x_window_t* w = calloc(1, sizeof(*w));
  if (!w) {
    close_if_idle();
    return 0;
  }
  w->window = window;
  w->token = token;
  w->next = g_windows;
  g_windows = w;
  XSelectInput(g_observer, window, StructureNotifyMask);
  XSync(g_observer, False);
  if (w->destroyed || w->failed) {
    int destroyed = w->destroyed;
    lifecycle_x_window_t* failed = unlink_record(w);
    if (failed) {
      if (failed->destroyed) shim_lifecycle_window_retire(failed->token);
      else shim_lifecycle_window_destroy_failed(failed->token);
      free(failed);
    }
    close_if_idle();
    return destroyed ? 1 : 0;
  }
  return 1;
}

/* Bind native-default popup and DevTools windows to their exact lifecycle
 * entry. A missing XID is retried by the common lifecycle drain. */
void shim_lifecycle_bind_browser_window(shim_lifecycle_browser_t* entry) {
  if (!entry || !entry->window_token || entry->window_bound || !entry->browser)
    return;
  cef_browser_host_t* host = entry->browser->get_host(entry->browser);
  Window window = host ? (Window)host->get_window_handle(host) : 0;
  if (host) host->base.release(&host->base);
  if (!window) return;

  shim_lifecycle_window_bind(entry->window_token, (uintptr_t)window);
  if (!shim_linux_lifecycle_windows_watch(p_cef_get_xdisplay(), window,
                                           entry->window_token))
    shim_lifecycle_window_destroy_failed(entry->window_token);
  /* Success means an observer is installed or the exact XID was already gone.
   * Failure retains the token as a blocker and must not be retried as retirement. */
  entry->window_bound = 1;
  if (entry->secure_devtools) shim_devtools_present(entry, (uintptr_t)window);
}
