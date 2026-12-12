//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"

extern void goCefBrandOutcome(int browser_id, int capture_only, const char* cause);
extern char* goCefBrandReadProduct(const char* result, int size);
extern char* goCefBrandReadFrame(const char* result, int size);
extern char* goCefBrandReadWorld(const char* result, int size);
extern char* goCefBrandMetadata(const char* result, int size,
                               const char* product, const char* user_agent);
extern int goCefBrandFullOverride(void);
extern void goCefSiteWorkerBypassResult(int handle, int request_id, int success);

cef_value_t* (*p_cef_parse_json_buffer)(const void*, size_t, cef_json_parser_options_t);

/* IDs are private to this page's native CEF DevTools session; AX uses low IDs. */
enum {
  BRAND_VERSION = 0x50000001,
  BRAND_FRAME,
  BRAND_WORLD,
  BRAND_METADATA,
  BRAND_APPLY
};

typedef struct shim_branding_state {
  cef_dev_tools_message_observer_t api;
  cef_registration_t* registration;
  int handle, browser_id, pending, loaded, settled, capture_only, branding_enabled;
  int site_worker_pending;
  char* product;
} branding_state_t;

/* Chromium supplies stable metadata from a real renderer. Never cache an
 * incomplete or page-controlled read. */
static char* cached_params;

static void settle(branding_state_t* state, const char* cause) {
  if (state->settled) return;
  state->settled = 1;
  state->pending = 0;
  if (state->branding_enabled)
    goCefBrandOutcome(state->browser_id, state->capture_only, cause);
}

static cef_dictionary_value_t* parse(const char* params) {
  if (!p_cef_parse_json_buffer) return NULL;
  cef_value_t* value = p_cef_parse_json_buffer(params, strlen(params), JSON_PARSER_RFC);
  if (!value) return NULL;
  cef_dictionary_value_t* result = value->get_dictionary(value);
  if (result) {
    cef_dictionary_value_t* copy = result->copy(result, 0);
    result->base.release(&result->base);
    result = copy;
  }
  value->base.release(&value->base);
  return result;
}

static void submit(branding_state_t* state, int id, const unsigned short* name,
                   const char* params, const char* failure) {
  if (state->settled) return;
  cef_browser_t* browser = shim_table_get(state->handle);
  if (!browser || browser->get_identifier(browser) != state->browser_id) return;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host || !host->execute_dev_tools_method) {
    if (host) host->base.release(&host->base);
    settle(state, "devtools_method_unavailable");
    return;
  }
  cef_dictionary_value_t* dictionary = params ? parse(params) : NULL;
  if (params && !dictionary) {
    host->base.release(&host->base);
    settle(state, "devtools_parameter_decode_failed");
    return;
  }
  cef_string_t method;
  shim_set_str(&method, name, shim_utf16_length(name));
  state->pending = id;
  int accepted = host->execute_dev_tools_method(host, id, &method, dictionary);
  host->base.release(&host->base);
  if (accepted != id) settle(state, failure);
}

static void apply(branding_state_t* state, const char* params) {
  submit(state, BRAND_APPLY, SHIM_UTF16_LITERAL("Emulation.setUserAgentOverride"),
         params, "override_submission_refused");
}

static void apply_to_waiting_pages(int source_handle) {
  /* Gormlin opens its first content browser at about:blank before the shell
   * navigates. Brand it as soon as the actual shell document supplies hints. */
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    branding_state_t* state = slot ? slot->branding : NULL;
    if (handle != source_handle && state && !state->capture_only &&
        !state->settled && !state->pending)
      apply(state, cached_params);
  }
}

static void get_frame(branding_state_t* state) {
  if (cached_params && !state->settled) {
    if (state->capture_only) settle(state, NULL);
    else apply(state, cached_params);
    return;
  }
  if (state->loaded && state->product && !state->pending)
    submit(state, BRAND_FRAME, SHIM_UTF16_LITERAL("Page.getFrameTree"),
           NULL, "frame_tree_submission_refused");
}

static void CEF_CALLBACK method_result(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, int id, int success, const void* result, size_t size) {
  branding_state_t* state = (branding_state_t*)self;
  if (browser && browser->get_identifier(browser) == state->browser_id &&
      id == state->site_worker_pending) {
    state->site_worker_pending = 0;
    goCefSiteWorkerBypassResult(state->handle, id, success);
    goto done;
  }
  if (!browser || browser->get_identifier(browser) != state->browser_id ||
      id != state->pending || state->settled) goto done;
  state->pending = 0;
  if (!success || size > 16384) {
    const char* cause = "metadata_read_failed";
    if (id == BRAND_VERSION) cause = "browser_get_version_failed";
    if (id == BRAND_FRAME) cause = "main_frame_read_failed";
    if (id == BRAND_WORLD) cause = "isolated_world_creation_failed";
    if (id == BRAND_APPLY) cause = "emulation_override_rejected";
    settle(state, cause);
    goto done;
  }
  char* params = NULL;
  switch (id) {
    case BRAND_VERSION:
      state->product = goCefBrandReadProduct(result, (int)size);
      if (state->product) get_frame(state);
      else settle(state, "browser_product_missing");
      break;
    case BRAND_FRAME:
      params = goCefBrandReadFrame(result, (int)size);
      if (params)
        submit(state, BRAND_WORLD, SHIM_UTF16_LITERAL("Page.createIsolatedWorld"),
               params, "isolated_world_submission_refused");
      else settle(state, "main_frame_id_missing");
      break;
    case BRAND_WORLD:
      params = goCefBrandReadWorld(result, (int)size);
      if (params)
        submit(state, BRAND_METADATA, SHIM_UTF16_LITERAL("Runtime.evaluate"),
               params, "metadata_read_submission_refused");
      else settle(state, "isolated_world_id_missing");
      break;
    case BRAND_METADATA:
      params = goCefBrandMetadata(result, (int)size, state->product,
                                  shim_branding_user_agent);
      if (!params && !cached_params) {
        settle(state, "authentic_user_agent_metadata_unavailable");
        break;
      }
      if (params) {
        if (!cached_params) {
          cached_params = params;
          params = NULL;
          apply_to_waiting_pages(state->handle);
        }
      }
      if (state->capture_only) settle(state, NULL);
      else apply(state, cached_params);
      break;
    case BRAND_APPLY:
      settle(state, NULL);
      break;
  }
  free(params);
done:
  if (browser) browser->base.release(&browser->base);
}

int shim_site_worker_bypass(int handle, int request_id, int bypass) {
  shim_slot_t* slot = shim_slot_get(handle);
  branding_state_t* state = slot ? slot->branding : NULL;
  if (!slot || slot->retiring || !state || !state->registration || state->site_worker_pending) return 1;
  cef_browser_t* browser = shim_table_get(handle);
  if (!browser || browser->get_identifier(browser) != state->browser_id) return 1;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host || !host->execute_dev_tools_method) {
    if (host) host->base.release(&host->base); return 1;
  }
  const char* params = bypass ? "{\"bypass\":true}" : "{\"bypass\":false}";
  cef_dictionary_value_t* dictionary = parse(params);
  if (!dictionary) {
    host->base.release(&host->base); return 1;
  }
  const unsigned short* name = SHIM_UTF16_LITERAL("Network.setBypassServiceWorker");
  cef_string_t method;
  shim_set_str(&method, name, shim_utf16_length(name));
  state->site_worker_pending = request_id;
  int accepted = host->execute_dev_tools_method(host, request_id, &method, dictionary);
  dictionary->base.release(&dictionary->base);
  host->base.release(&host->base);
  if (accepted == request_id) return 0;
  state->site_worker_pending = 0;
  return 1;
}
static int CEF_CALLBACK message(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const void* data, size_t size) {
  (void)self; (void)data; (void)size;
  if (browser) browser->base.release(&browser->base);
  return 0;
}

static void CEF_CALLBACK event(cef_dev_tools_message_observer_t* self,
    cef_browser_t* browser, const cef_string_t* method, const void* params, size_t size) {
  (void)self; (void)method; (void)params; (void)size;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK attached(cef_dev_tools_message_observer_t* self,
                                  cef_browser_t* browser) {
  (void)self;
  if (browser) browser->base.release(&browser->base);
}

static void CEF_CALLBACK detached(cef_dev_tools_message_observer_t* self,
                                  cef_browser_t* browser) {
  settle((branding_state_t*)self, "devtools_target_detached");
  if (browser) browser->base.release(&browser->base);
}

void shim_branding_create(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  int branding_enabled = shim_branding_user_agent[0] && !goCefBrandFullOverride();
  if (!slot || slot->retiring || !slot->browser || slot->branding_attempted ||
      (!shim_kind_is_page(slot->context_kind) && slot->context_kind != SHIM_CONTEXT_SHELL)) return;
  int capture_only = slot->context_kind == SHIM_CONTEXT_SHELL;
  if (branding_enabled && capture_only && cached_params) return;
  slot->branding_attempted = 1;
  cef_browser_host_t* host = slot->browser->get_host(slot->browser);
  int browser_id = slot->browser_id;
  if (!host || !host->add_dev_tools_message_observer) {
    if (host) host->base.release(&host->base);
    goCefBrandOutcome(browser_id, capture_only, "devtools_observer_unavailable");
    return;
  }
  branding_state_t* state = (branding_state_t*)shim_nav_rc_new(
      sizeof(cef_dev_tools_message_observer_t), sizeof(*state));
  if (!state) {
    host->base.release(&host->base);
    goCefBrandOutcome(browser_id, capture_only, "devtools_observer_allocation_failed");
    return;
  }
  state->handle = handle;
  state->browser_id = browser_id;
  state->capture_only = capture_only;
  state->branding_enabled = branding_enabled;
  state->api.on_dev_tools_message = message;
  state->api.on_dev_tools_method_result = method_result;
  state->api.on_dev_tools_event = event;
  state->api.on_dev_tools_agent_attached = attached;
  state->api.on_dev_tools_agent_detached = detached;
  state->api.base.add_ref(&state->api.base); /* transfer to CEF */
  state->registration = host->add_dev_tools_message_observer(host, &state->api);
  host->base.release(&host->base);
  slot = shim_slot_get(handle);
  if (!state->registration || !slot || slot->retiring) {
    settle(state, "devtools_observer_registration_failed");
    if (state->registration) state->registration->base.release(&state->registration->base);
    state->api.base.release(&state->api.base);
    return;
  }
  slot->branding = state;
  if (!branding_enabled) return;
  if (cached_params) apply(state, cached_params);
  else submit(state, BRAND_VERSION, SHIM_UTF16_LITERAL("Browser.getVersion"),
              NULL, "browser_get_version_submission_refused");
}

void shim_branding_load(int handle, cef_frame_t* frame) {
  shim_branding_create(handle);
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || !slot->branding || !slot->branding->branding_enabled) return;
  branding_state_t* state = slot->branding;
  if (state->capture_only && !shim_frame_url_has_prefix(frame, "gormlin://shell/")) return;
  if (!cached_params && shim_frame_url_has_prefix(frame, "about:blank")) return;
  state->loaded = 1;
  if (!state->pending) get_frame(state);
}

void shim_branding_retire(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || !slot->branding) return;
  branding_state_t* state = slot->branding;
  slot->branding = NULL;
  settle(state, "browser_closed_before_override");
  free(state->product);
  state->registration->base.release(&state->registration->base);
  state->api.base.release(&state->api.base);
}
