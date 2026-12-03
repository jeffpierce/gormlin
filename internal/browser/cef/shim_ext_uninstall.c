//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_ext_uninstall.h"

#define EXT_UNINSTALL_RESULT_CAP 16384

extern void goCefExtUninstallResult(int message_id, int success, char* payload, int size);

typedef struct {
  cef_dev_tools_message_observer_t api;
  int message_id;
  int browser_id;
} uninstall_observer_t;

/* CEF hands every observer callback its own reference to `browser`; each one
 * releases it once, after its last use, as shim_ax_read.c does
 * (gormlin_bugs:588). */
static int CEF_CALLBACK uninstall_message(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const void* message, size_t size) {
  (void)self; (void)message; (void)size;
  if (browser) browser->base.release(&browser->base);
  return 0; /* Let CEF parse the result envelope. */
}

static void CEF_CALLBACK uninstall_result(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, int message_id, int success, const void* reply, size_t size) {
  uninstall_observer_t* observer = (uninstall_observer_t*)self;
  if (message_id != observer->message_id || browser == NULL ||
      browser->get_identifier(browser) != observer->browser_id) goto done;
  if (size > EXT_UNINSTALL_RESULT_CAP) {
    static char oversized[] = "{\"message\":\"Chrome's uninstall result was too large\"}";
    goCefExtUninstallResult(message_id, 0, oversized, sizeof(oversized) - 1);
    goto done;
  }
  goCefExtUninstallResult(message_id, success, (char*)reply, (int)size);
done:
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK uninstall_event(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const cef_string_t* method, const void* params, size_t size) {
  (void)self; (void)method; (void)params; (void)size;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK uninstall_attached(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser) {
  (void)self;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK uninstall_detached(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser) {
  uninstall_observer_t* observer = (uninstall_observer_t*)self;
  static char detached[] = "{\"message\":\"Chrome's extension page disconnected\"}";
  goCefExtUninstallResult(observer->message_id, 0, detached, sizeof(detached) - 1);
  if (browser) browser->base.release(&browser->base);
}

static cef_registration_t* observe(cef_browser_host_t* host, int message_id, int browser_id) {
  uninstall_observer_t* observer = (uninstall_observer_t*)shim_nav_rc_new(
      sizeof(cef_dev_tools_message_observer_t), sizeof(*observer));
  if (!observer) return NULL;
  observer->message_id = message_id;
  observer->browser_id = browser_id;
  observer->api.on_dev_tools_message = uninstall_message;
  observer->api.on_dev_tools_method_result = uninstall_result;
  observer->api.on_dev_tools_event = uninstall_event;
  observer->api.on_dev_tools_agent_attached = uninstall_attached;
  observer->api.on_dev_tools_agent_detached = uninstall_detached;
  observer->api.base.add_ref(&observer->api.base);
  cef_registration_t* registration = host->add_dev_tools_message_observer(host, &observer->api);
  observer->api.base.release(&observer->api.base);
  return registration;
}

static int dark_profile(cef_browser_host_t* host) {
  cef_request_context_t* context = host->get_request_context(host);
  if (!context) return 0;
  int dark = shim_profile_is_dark(context);
  context->base.base.release(&context->base.base);
  return dark;
}

static int anchor(cef_browser_host_t* host, unsigned long long owner, shim_ext_uninstall_t* state) {
#if defined(_WIN32)
  HWND child = host->get_window_handle(host);
  HWND main = (HWND)(uintptr_t)owner;
  RECT main_bounds, previous;
  if (!IsWindowVisible(main) || IsIconic(main))
    return SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE;
  if (!child || child == main || GetAncestor(child, GA_ROOT) != main ||
      !GetWindowRect(main, &main_bounds) || !GetWindowRect(child, &previous))
    return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  HWND parent = GetParent(child);
  POINT old = {previous.left, previous.top};
  POINT center = {main_bounds.left + (main_bounds.right - main_bounds.left) / 2,
                  main_bounds.top + (main_bounds.bottom - main_bounds.top) / 2};
  if (!parent || !ScreenToClient(parent, &center) || !ScreenToClient(parent, &old))
    return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  /* Position Chrome's 1px dialog host at the center of its native root.
   * Chrome constructs the window-modal widget from that host; Win32 uses
   * the top-level ancestor as the owner of a popup parented to a child. */
  if (!SetWindowPos(child, HWND_BOTTOM, center.x, center.y, 0, 0,
                    SWP_NOSIZE | SWP_NOACTIVATE)) return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
  state->child = (unsigned long long)(uintptr_t)child;
  state->x = old.x;
  state->y = old.y;
  return 0;
#else
  /* ExtensionUninstall refuses before native dispatch on Linux and macOS. */
  (void)host; (void)owner; (void)state;
  return SHIM_EXT_UNINSTALL_ANCHOR_FAILED;
#endif
}

void shim_ext_uninstall_end(int handle, shim_ext_uninstall_t* state) {
  cef_registration_t* registration = (cef_registration_t*)state->registration;
  if (registration) registration->base.release(&registration->base);
#if defined(_WIN32)
  cef_browser_t* browser = shim_table_get(handle);
  if (state->child && browser && browser->get_identifier(browser) == state->browser_id) {
    HWND child = (HWND)(uintptr_t)state->child;
    state->restore_failed = !SetWindowPos(child, NULL, state->x, state->y, 0, 0,
                                         SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOZORDER);
  }
#else
  (void)handle;
#endif
  state->registration = NULL;
  state->child = 0;
}

const char* shim_ext_uninstall_begin(int handle, unsigned long long owner,
    int message_id, const void* request, size_t request_size, shim_ext_uninstall_t* state) {
  cef_browser_t* browser = shim_ext_is_control(handle) ? shim_table_get(handle) : NULL;
  if (!browser) return "The Chrome extension page is gone; try the operation again";
  cef_frame_t* frame = browser->get_main_frame(browser);
  if (!frame) return "The Chrome extension page has no main frame";
  int is_extensions = shim_frame_url_has_prefix(frame, EXT_URL_PREFIX "/");
  frame->base.release(&frame->base);
  if (!is_extensions) return "The Chrome extension page navigated away; try the operation again";
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return "The Chrome extension page is gone; try the operation again";
  const char* error = NULL;
  state->browser_id = browser->get_identifier(browser);
  if (!host->add_dev_tools_message_observer || !host->send_dev_tools_message) {
    error = "CEF's native DevTools connection is unavailable";
  } else if ((state->anchor_failure = anchor(host, owner, state)) != 0) {
    error = "Chrome's uninstall confirmation cannot be attached to Gormlin's main window";
    if (state->anchor_failure == SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE)
      error = "Show or restore Gormlin's main window before removing an extension.";
  } else {
    state->dark = dark_profile(host);
    state->registration = observe(host, message_id, state->browser_id);
    if (!state->registration) {
      error = "CEF refused to observe Chrome's uninstall result";
    } else if (!host->send_dev_tools_message(host, request, request_size)) {
      error = "CEF refused to send the uninstall request to Chrome";
    }
  }
  host->base.release(&host->base);
  if (error) shim_ext_uninstall_end(handle, state);
  return error;
}
