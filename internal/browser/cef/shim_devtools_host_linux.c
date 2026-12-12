//go:build linux

#include "shim_internal.h"

/* A separate X connection owns the frames and their window-manager messages.
 * CEF is free to map its child while the frame itself is still unmapped. */
static Display* display;
static Window quarantine;
static Atom wm_delete;

int shim_devtools_quarantine_ready(void) {
  if (quarantine) return 1;
  Display* cef_display = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
  display = cef_display ? XOpenDisplay(DisplayString(cef_display)) : NULL;
  if (!display) {
    shim_secure_surface_receipt("devtools_window", "x_display_unavailable", "profile_refused", 0, 0, 0);
    return 0;
  }
  quarantine = XCreateSimpleWindow(display, DefaultRootWindow(display), 0, 0, 1, 1, 0, 0, 0);
  wm_delete = XInternAtom(display, "WM_DELETE_WINDOW", False);
  XSync(display, False);
  if (!quarantine) {
    shim_secure_surface_receipt("devtools_window", "native_quarantine_unavailable", "profile_refused", 0, 0, 0);
    shim_devtools_stop();
  }
  return quarantine != 0;
}

uintptr_t shim_devtools_frame_create(shim_lifecycle_browser_t* e, int* error) {
  (void)e;
  (void)error;
  Window frame = XCreateSimpleWindow(display, DefaultRootWindow(display), 0, 0, 1000, 720, 0, 0, 0);
  if (!frame) return 0;
  XStoreName(display, frame, "DevTools");
  XSelectInput(display, frame, StructureNotifyMask);
  XSetWMProtocols(display, frame, &wm_delete, 1);
  XSync(display, False); /* CEF uses a different X connection. */
  return (uintptr_t)frame;
}

void shim_devtools_child_info(cef_window_info_t* wi, uintptr_t frame) {
  wi->parent_window = frame ? (Window)frame : quarantine;
  wi->bounds = (cef_rect_t){0, 0, 1000, 720};
  wi->runtime_style = CEF_RUNTIME_STYLE_CHROME;
}

void shim_devtools_present(shim_lifecycle_browser_t* e, uintptr_t child) {
  if (e->close_on_created || e->presented) return;
  Window root = 0, parent = 0, *children = NULL;
  unsigned int count = 0;
  int found = XQueryTree(display, (Window)child, &root, &parent, &children, &count);
  if (children) XFree(children);
  if (!found || parent != (Window)e->devtools_frame) {
    shim_devtools_reject(e, "native_parent_mismatch", 0);
    return;
  }
  if (!shim_profile_show_allowed(e->profile)) {
    shim_devtools_reject(e, "secure_signed_out", 0);
    return;
  }
  XMapRaised(display, parent);
  XSync(display, False);
  shim_lifecycle_presented(e->browser);
}

void shim_devtools_platform_poll(void) {
  while (display && XPending(display)) {
    XEvent event;
    XNextEvent(display, &event);
    if (event.type != ClientMessage && event.type != ConfigureNotify) continue;
    for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
      if (!e->browser || e->retired || e->devtools_frame != (uintptr_t)event.xany.window) continue;
      if (event.type == ClientMessage && (Atom)event.xclient.data.l[0] == wm_delete) {
        int rc = shim_lifecycle_close(e->token, shim_lifecycle_attempt, 0);
        if (rc <= 0) shim_secure_surface_receipt("devtools_window", "operator_close", "close_failed", e->profile, e->browser_id, rc);
      } else if (event.type == ConfigureNotify) {
        cef_browser_host_t* host = e->browser->get_host(e->browser);
        Window child = host ? (Window)host->get_window_handle(host) : 0;
        if (host) host->base.release(&host->base);
        if (child) XMoveResizeWindow(display, child, 0, 0, event.xconfigure.width, event.xconfigure.height);
      }
      break;
    }
  }
}

void shim_devtools_release(shim_lifecycle_browser_t* e) {
  if (!e->devtools_frame) return;
  XDestroyWindow(display, (Window)e->devtools_frame);
  XSync(display, False);
  e->devtools_frame = 0;
  shim_lifecycle_window_retire(e->root_window_token);
  e->root_window_token = 0;
}

void shim_devtools_stop(void) {
  if (display) XCloseDisplay(display);
  display = NULL;
  quarantine = 0;
}
