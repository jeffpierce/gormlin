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

/* Browser references the AX callbacks consumed, and how many of those releases
 * dropped the last reference to CEF's per-call wrapper (read by the
 * ceftrustedinput witness, browser_ref_witness.go). UI thread only. */
long shim_ax_browser_refs_released, shim_ax_browser_refs_last;

/* CEF hands every observer callback its own reference to `browser` (the C++
 * wrapper adopts it: libcef_dll/cpptoc/dev_tools_message_observer_cpptoc.cc
 * with ctocpp_ref_counted.h Wrap). Each callback releases it once, on every
 * exit, after its last use (gormlin_bugs:588). */
static void ax_consume(cef_browser_t* browser) {
  if (browser == NULL) return;
  shim_ax_browser_refs_released++;
  if (browser->base.release(&browser->base)) shim_ax_browser_refs_last++;
}

static int CEF_CALLBACK ax_message(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const void* message, size_t message_size) {
  (void)self; (void)message; (void)message_size;
  ax_consume(browser);
  return 0; /* Let CEF dispatch method results to ax_method_result. */
}

/* CEF calls each observer callback through its C-to-C++ adapter. Supplying
 * only the method-result callback leaves a NULL function pointer when the
 * DevTools agent attaches for the first AX request. Keep all callbacks valid. */
static void CEF_CALLBACK ax_event(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const cef_string_t* method,
    const void* params, size_t params_size) {
  (void)self; (void)method; (void)params; (void)params_size;
  ax_consume(browser);
}

static void CEF_CALLBACK ax_agent_attached(
    cef_dev_tools_message_observer_t* self, cef_browser_t* browser) {
  ax_observer_t* observer = (ax_observer_t*)self;
  shim_slot_t* slot = shim_slot_get(observer->handle);
  int expected_id = observer->browser_id;
  if (slot && !slot->retiring && slot->browser_id == expected_id &&
      browser != NULL && browser->get_identifier(browser) == expected_id)
    goCefAXLifecycle(observer->handle, observer->browser_id, 1);
  ax_consume(browser);
}

static void CEF_CALLBACK ax_agent_detached(
    cef_dev_tools_message_observer_t* self, cef_browser_t* browser) {
  ax_observer_t* observer = (ax_observer_t*)self;
  shim_slot_t* slot = shim_slot_get(observer->handle);
  int expected_id = observer->browser_id;
  if (slot && !slot->retiring && slot->browser_id == expected_id &&
      browser != NULL && browser->get_identifier(browser) == expected_id)
    goCefAXLifecycle(observer->handle, observer->browser_id, 2);
  ax_consume(browser);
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
      message_id <= 0) goto done;
  if (browser->get_identifier(browser) != expected_id) goto done;
  if (result_size > AX_RESULT_CAP || result_size > 2147483647u) {
    /* No bytes cross; the length alone tells the receipt how far over it was. */
    goCefAXResult(handle, message_id, success, NULL,
                  result_size > 2147483647u ? 2147483647 : (int)result_size, 1);
    goto done;
  }
  goCefAXResult(handle, message_id, success, (const char*)result,
                (int)result_size, 0);
done:
  ax_consume(browser);
}

void shim_ax_retire(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot) return;
  cef_registration_t* registration = slot->ax_registration;
  slot->ax_registration = NULL;
  if (registration != NULL) registration->base.release(&registration->base);
}

/* Refusal outcomes; ax_refusal.go (observedRefusals) names each one. */
enum {
  OBSERVED_TAB_GONE = 1, OBSERVED_INVALID = 2, OBSERVED_NOT_READABLE = 3,
  OBSERVED_NO_HOST = 4, OBSERVED_OBSERVER_REFUSED = 5, OBSERVED_FORMAT = 6,
  OBSERVED_SUBMIT_REFUSED = 7
};

static int observed_read(int handle, int message_id, int read_kind, int* call_returned) {
  *call_returned = 0;
  if (message_id <= 0 || handle <= 0) return OBSERVED_INVALID;
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring) return OBSERVED_TAB_GONE;
  cef_browser_t* browser = shim_table_get(handle);
  if (browser == NULL) return OBSERVED_TAB_GONE;
  if (!shim_kind_is_host_readable(slot->context_kind) &&
      !(read_kind == 2 && slot->context_kind == SHIM_CONTEXT_AGENT))
    return OBSERVED_NOT_READABLE;
  int browser_id = slot->browser_id;
  cef_browser_host_t* host = browser->get_host(browser);
  if (host == NULL) return OBSERVED_NO_HOST;
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->browser_id != browser_id ||
      slot->browser != browser) {
    host->base.release(&host->base);
    return OBSERVED_TAB_GONE;
  }
  if (slot->ax_registration == NULL) {
    ax_observer_t* observer = (ax_observer_t*)shim_nav_rc_new(
        sizeof(cef_dev_tools_message_observer_t), sizeof(ax_observer_t));
    if (observer == NULL) {
      host->base.release(&host->base);
      return OBSERVED_OBSERVER_REFUSED;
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
      return registration == NULL ? OBSERVED_OBSERVER_REFUSED : OBSERVED_TAB_GONE;
    }
    slot->ax_registration = registration;
  }
  /* Fixed private reads: a compositor screenshot, the frame tree or computed AX tree. No
   * focus, visibility, emulation, navigation, arbitrary protocol method or
   * remote debugging endpoint. All go out as raw messages carrying our own
   * id. execute_dev_tools_method treats its id as a suggestion: once this
   * page's UA-CH branding (shim_branding_cdp.c, ids 0x50000001..) has run,
   * it reassigns a lower id to the next one and returns that
   * (cef_browser_capi.h:611-619), and the reply would never match. */
  char request[256];
  int length = read_kind == 1
      ? snprintf(request, sizeof(request),
            "{\"id\":%d,\"method\":\"Page.captureScreenshot\",\"params\":{"
            "\"format\":\"png\",\"fromSurface\":true,\"captureBeyondViewport\":false}}",
            message_id)
      : snprintf(request, sizeof(request), "{\"id\":%d,\"method\":\"%s\"}", message_id,
            read_kind == 2 ? "Page.getFrameTree" : "Accessibility.getFullAXTree");
  if (length <= 0 || length >= (int)sizeof(request)) {
    host->base.release(&host->base);
    *call_returned = length;
    return OBSERVED_FORMAT;
  }
  int submitted = host->send_dev_tools_message(host, request, (size_t)length);
  host->base.release(&host->base);
  *call_returned = submitted;
  return submitted ? 0 : OBSERVED_SUBMIT_REFUSED;
}

int shim_ax_read(int handle, int message_id, int* call_returned) {
  return observed_read(handle, message_id, 0, call_returned);
}

int shim_renderer_capture(int handle, int message_id, int* call_returned) {
  return observed_read(handle, message_id, 1, call_returned);
}

int shim_frame_tree(int handle, int message_id, int* call_returned) {
  return observed_read(handle, message_id, 2, call_returned);
}
