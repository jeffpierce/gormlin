//go:build windows || darwin || linux

#include "shim_internal.h"
#include <stdio.h>

/* One observer per content handle. CEF owns the observer through registration;
 * the registration is released with the browser slot. The Go pending map
 * qualifies every result by handle and message id, including late replies. */
#define AX_RESULT_CAP (48 * 1024 * 1024)

typedef struct {
  cef_dev_tools_message_observer_t api;
  int handle;
  int browser_id;
} ax_observer_t;

static int CEF_CALLBACK ax_message(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const void* message, size_t message_size) {
  (void)self; (void)browser; (void)message; (void)message_size;
  return 0; /* Let CEF dispatch method results to ax_method_result. */
}

/* CEF calls each observer callback through its C-to-C++ adapter. Supplying
 * only the method-result callback leaves a NULL function pointer when the
 * DevTools agent attaches for the first AX request. Keep all callbacks valid. */
static void CEF_CALLBACK ax_event(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const cef_string_t* method,
    const void* params, size_t params_size) {
  (void)self; (void)browser; (void)method; (void)params; (void)params_size;
}

static void CEF_CALLBACK ax_agent_attached(
    cef_dev_tools_message_observer_t* self, cef_browser_t* browser) {
  ax_observer_t* observer = (ax_observer_t*)self;
  shim_slot_t* slot = shim_slot_get(observer->handle);
  int expected_id = observer->browser_id;
  if (slot && !slot->retiring && slot->browser_id == expected_id &&
      browser != NULL && browser->get_identifier(browser) == expected_id)
    goCefAXLifecycle(observer->handle, observer->browser_id, 1);
}

static void CEF_CALLBACK ax_agent_detached(
    cef_dev_tools_message_observer_t* self, cef_browser_t* browser) {
  ax_observer_t* observer = (ax_observer_t*)self;
  shim_slot_t* slot = shim_slot_get(observer->handle);
  int expected_id = observer->browser_id;
  if (slot && !slot->retiring && slot->browser_id == expected_id &&
      browser != NULL && browser->get_identifier(browser) == expected_id)
    goCefAXLifecycle(observer->handle, observer->browser_id, 2);
}

static void CEF_CALLBACK ax_method_result(
    cef_dev_tools_message_observer_t* self, cef_browser_t* browser,
    int message_id, int success, const void* result, size_t result_size) {
  ax_observer_t* observer = (ax_observer_t*)self;
  int handle = observer->handle;
  shim_slot_t* slot = shim_slot_get(handle);
  int expected_id = observer->browser_id;
  if (!slot || slot->retiring || slot->browser == NULL || browser == NULL ||
      slot->browser_id != expected_id ||
      message_id <= 0) return;
  if (browser->get_identifier(browser) != expected_id) return;
  if (result_size > AX_RESULT_CAP || result_size > 2147483647u) {
    /* No bytes cross; the length alone tells the receipt how far over it was. */
    goCefAXResult(handle, message_id, success, NULL,
                  result_size > 2147483647u ? 2147483647 : (int)result_size, 1);
    return;
  }
  goCefAXResult(handle, message_id, success, (const char*)result,
                (int)result_size, 0);
}

void shim_ax_retire(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot) return;
  cef_registration_t* registration = slot->ax_registration;
  slot->ax_registration = NULL;
  if (registration != NULL) registration->base.release(&registration->base);
}

static int observed_read(int handle, int message_id, int capture) {
  if (message_id <= 0 || handle <= 0) return 2;
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring) return 1;
  cef_browser_t* browser = shim_table_get(handle);
  if (browser == NULL || !shim_kind_is_host_readable(slot->context_kind)) return 1;
  int browser_id = slot->browser_id;
  cef_browser_host_t* host = browser->get_host(browser);
  if (host == NULL) return 1;
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->browser_id != browser_id ||
      slot->browser != browser) {
    host->base.release(&host->base);
    return 1;
  }
  if (slot->ax_registration == NULL) {
    ax_observer_t* observer = (ax_observer_t*)shim_nav_rc_new(
        sizeof(cef_dev_tools_message_observer_t), sizeof(ax_observer_t));
    if (observer == NULL) {
      host->base.release(&host->base);
      return 1;
    }
    observer->handle = handle;
    observer->browser_id = browser_id;
    observer->api.on_dev_tools_message = ax_message;
    observer->api.on_dev_tools_method_result = ax_method_result;
    observer->api.on_dev_tools_event = ax_event;
    observer->api.on_dev_tools_agent_attached = ax_agent_attached;
    observer->api.on_dev_tools_agent_detached = ax_agent_detached;
    /* cef_base_capi.h requires add_ref for every new pointer copy. The
     * observer registration holds its own copy until registration teardown
     * (cef_browser_capi.h). Transfer that copy, then release only our initial
     * shim reference below. Without this add_ref the callback table was freed
     * before agent attach and CEF later called through released memory. */
    observer->api.base.add_ref(&observer->api.base);
    cef_registration_t* registration = host->add_dev_tools_message_observer(
        host, &observer->api);
    observer->api.base.release(&observer->api.base);
    slot = shim_slot_get(handle);
    if (registration == NULL || !slot || slot->retiring ||
        slot->browser_id != browser_id) {
      if (registration) registration->base.release(&registration->base);
      host->base.release(&host->base);
      return 1;
    }
    slot->ax_registration = registration;
  }
  if (capture) {
    /* A fixed, private compositor read. No focus, visibility, emulation,
     * navigation, arbitrary protocol method or remote debugging endpoint. */
    char request[256];
    int length = snprintf(request, sizeof(request),
        "{\"id\":%d,\"method\":\"Page.captureScreenshot\",\"params\":{"
        "\"format\":\"png\",\"fromSurface\":true,\"captureBeyondViewport\":false}}",
        message_id);
    int submitted = length > 0 && length < (int)sizeof(request) &&
        host->send_dev_tools_message(host, request, (size_t)length);
    host->base.release(&host->base);
    return submitted ? 0 : 1;
  }
  static const unsigned short name[] = {
      'A','c','c','e','s','s','i','b','i','l','i','t','y','.',
      'g','e','t','F','u','l','l','A','X','T','r','e','e'};
  cef_string_t method;
  shim_set_str(&method, name, sizeof(name) / sizeof(name[0]));
  int submitted = host->execute_dev_tools_method(host, message_id, &method, NULL);
  host->base.release(&host->base);
  return submitted == message_id ? 0 : 1;
}

int shim_ax_read(int handle, int message_id) {
  return observed_read(handle, message_id, 0);
}

int shim_renderer_capture(int handle, int message_id) {
  return observed_read(handle, message_id, 1);
}
