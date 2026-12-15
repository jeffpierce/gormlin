//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/cef_version.h"
#include <ctype.h>
#include <stdlib.h>
#include <string.h>

#define BRAND_WORKER_MAX_BYTES (16u * 1024u * 1024u)

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern int goCefBrandFullOverride(void);
extern void goCefBrandWorkerOutcome(int browser_id, const char* outcome,
                                    const char* cause);

typedef struct {
  cef_response_filter_t filter;
  int browser_id;
  unsigned char* input;
  size_t input_size;
  size_t input_capacity;
  unsigned char* output;
  size_t output_size;
  size_t output_pos;
  int prepared;
  int passthrough;
  int reported;
  char script[4096];
} worker_filter_t;

static void worker_outcome(worker_filter_t* f, const char* outcome,
                           const char* cause) {
  if (f->reported) return;
  f->reported = 1;
  goCefBrandWorkerOutcome(f->browser_id, outcome, cause);
}

static void worker_filter_destroy(void* self) {
  worker_filter_t* f = (worker_filter_t*)self;
  if (f->output != f->input) free(f->output);
  free(f->input);
}

static int CEF_CALLBACK worker_filter_init(cef_response_filter_t* self) {
  (void)self;
  return 1;
}

static int worker_prepare_output(worker_filter_t* f) {
  size_t at = shim_branding_worker_directive_end(f->input, f->input_size);
  size_t script_len = strlen(f->script), add = script_len + 2;
  if (f->input_size > BRAND_WORKER_MAX_BYTES ||
      add > (size_t)-1 - f->input_size) return 0;
  f->output_size = f->input_size + add;
  f->output = (unsigned char*)malloc(f->output_size ? f->output_size : 1);
  if (f->output == NULL) return 0;
  memcpy(f->output, f->input, at);
  memcpy(f->output + at, f->script, script_len);
  f->output[at + script_len] = ';';
  f->output[at + script_len + 1] = '\n';
  memcpy(f->output + at + add, f->input + at, f->input_size - at);
  f->prepared = 1;
  worker_outcome(f, "applied", NULL);
  return 1;
}

static int worker_reserve(worker_filter_t* f, size_t extra) {
  size_t needed, cap;
  unsigned char* next;
  if (extra > BRAND_WORKER_MAX_BYTES - f->input_size) return 0;
  needed = f->input_size + extra;
  if (needed <= f->input_capacity) return 1;
  cap = f->input_capacity ? f->input_capacity : 4096;
  while (cap < needed && cap <= BRAND_WORKER_MAX_BYTES / 2) cap *= 2;
  if (cap < needed) cap = needed;
  next = (unsigned char*)realloc(f->input, cap);
  if (next == NULL) return 0;
  f->input = next;
  f->input_capacity = cap;
  return 1;
}

static cef_response_filter_status_t CEF_CALLBACK worker_filter_data(
    cef_response_filter_t* self, void* data_in, size_t data_in_size,
    size_t* data_in_read, void* data_out, size_t data_out_size,
    size_t* data_out_written) {
  worker_filter_t* f = (worker_filter_t*)self;
  *data_in_read = 0;
  *data_out_written = 0;
  if (data_out_size == 0 || data_out == NULL) return RESPONSE_FILTER_NEED_MORE_DATA;
  if (!f->passthrough && !f->prepared && data_in_size > 0) {
    if (worker_reserve(f, data_in_size)) {
      memcpy(f->input + f->input_size, data_in, data_in_size);
      f->input_size += data_in_size;
      *data_in_read = data_in_size;
      return RESPONSE_FILTER_NEED_MORE_DATA;
    }
    f->passthrough = 1;
    worker_outcome(f, "skipped", "worker_source_buffer_limit_or_allocation_failed");
  }
  if (!f->passthrough && !f->prepared && data_in_size == 0) {
    if (!worker_prepare_output(f)) {
      f->passthrough = 1;
      f->output = f->input;
      f->output_size = f->input_size;
      worker_outcome(f, "skipped", "worker_output_allocation_failed");
    }
  }
  if (f->passthrough && f->output == NULL && f->input_size > 0) {
    f->output = f->input;
    f->output_size = f->input_size;
  }
  if (f->output != NULL && f->output_pos < f->output_size) {
    size_t remain = f->output_size - f->output_pos;
    size_t take = remain < data_out_size ? remain : data_out_size;
    memcpy(data_out, f->output + f->output_pos, take);
    f->output_pos += take;
    *data_out_written = take;
    if (f->output_pos < f->output_size) return RESPONSE_FILTER_NEED_MORE_DATA;
  }
  if (f->passthrough && data_in_size > 0) {
    size_t take = data_in_size < data_out_size - *data_out_written
                      ? data_in_size : data_out_size - *data_out_written;
    memcpy((unsigned char*)data_out + *data_out_written, data_in, take);
    *data_in_read = take;
    *data_out_written += take;
    return RESPONSE_FILTER_NEED_MORE_DATA;
  }
  return data_in_size == 0 && (f->prepared || f->passthrough)
             ? RESPONSE_FILTER_DONE : RESPONSE_FILTER_NEED_MORE_DATA;
}

static int request_has_integrity(cef_request_t* request) {
  static const char* names[] = {"Integrity", "Sec-Fetch-Integrity"};
  unsigned short wide[64];
  cef_string_t name;
  int i;
  if (request == NULL || request->get_header_by_name == NULL) return 0;
  for (i = 0; i < 2; i++) {
    size_t j, n = strlen(names[i]);
    cef_string_userfree_t value;
    for (j = 0; j < n; j++) wide[j] = (unsigned char)names[i][j];
    wide[n] = 0;
    shim_set_str(&name, wide, (int)n);
    value = request->get_header_by_name(request, &name);
    if (value != NULL && value->length > 0) {
      if (p_cef_string_userfree_utf16_free != NULL)
        p_cef_string_userfree_utf16_free((void*)value);
      return 1;
    }
    if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
      p_cef_string_userfree_utf16_free((void*)value);
  }
  return 0;
}

static int mime_is_script(cef_response_t* response) {
  cef_string_userfree_t value;
  char mime[96];
  size_t i, n;
  if (response->get_mime_type == NULL) return 0;
  value = response->get_mime_type(response);
  if (value == NULL || value->str == NULL) goto no;
  n = value->length < sizeof(mime) - 1 ? value->length : sizeof(mime) - 1;
  for (i = 0; i < n; i++) mime[i] = (char)tolower((unsigned char)value->str[i]);
  mime[n] = 0;
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
  return strcmp(mime, "text/javascript") == 0 ||
         strcmp(mime, "application/javascript") == 0 ||
         strcmp(mime, "text/ecmascript") == 0 ||
         strcmp(mime, "application/ecmascript") == 0;
no:
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
  return 0;
}

cef_response_filter_t* CEF_CALLBACK shim_branding_worker_filter(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response) {
  worker_filter_t* f = NULL;
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int handle = id > 0 ? shim_table_find_by_browser_id(id) : 0;
  shim_slot_t* slot = shim_slot_get(handle);
  cef_resource_type_t type = request != NULL && request->get_resource_type != NULL
                                 ? request->get_resource_type(request)
                                 : RT_SUB_RESOURCE;
  (void)self;
  if (type != RT_WORKER) goto done;
  if (slot == NULL || !shim_kind_is_page(slot->context_kind)) {
    goCefBrandWorkerOutcome(id, "skipped", "worker_page_context_missing");
    goto done;
  }
  if (goCefBrandFullOverride()) {
    goCefBrandWorkerOutcome(id, "skipped", "full_user_agent_override_enabled");
    goto done;
  }
  if (request == NULL || response == NULL) {
    goCefBrandWorkerOutcome(id, "skipped", "worker_response_unavailable");
    goto done;
  }
  if (request_has_integrity(request)) {
    goCefBrandWorkerOutcome(id, "skipped", "worker_integrity_header_present");
    goto done;
  }
  if (response->get_status == NULL || response->get_status(response) < 200 ||
      response->get_status(response) >= 300) {
    goCefBrandWorkerOutcome(id, "skipped", "worker_http_status_not_2xx");
    goto done;
  }
  if (!mime_is_script(response)) {
    goCefBrandWorkerOutcome(id, "skipped", "worker_response_not_javascript");
    goto done;
  }
  f = (worker_filter_t*)shim_nav_rc_new_dtor(
      sizeof(cef_response_filter_t), sizeof(*f), worker_filter_destroy);
  if (f == NULL || !shim_branding_worker_build_script(f->script,
                                                       sizeof(f->script))) {
    if (f != NULL) f->filter.base.release(&f->filter.base);
    goCefBrandWorkerOutcome(id, "failed", "worker_filter_allocation_or_script_failed");
    f = NULL;
    goto done;
  }
  f->browser_id = id;
  f->filter.init_filter = worker_filter_init;
  f->filter.filter = worker_filter_data;
done:
  if (response != NULL) response->base.release(&response->base);
  if (request != NULL) request->base.release(&request->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return f != NULL ? &f->filter : NULL;
}
