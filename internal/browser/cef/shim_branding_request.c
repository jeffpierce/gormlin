//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_slot_state.h"
#include "shim_context_kind.h"
#include "include/cef_version.h"
#include <stdio.h>

extern int goCefBrandFullOverride(void);
extern void goCefBrandRequestOutcome(int browser_id, int navigation,
                                     const char* cause);

static void ascii_wide(const char* source, unsigned short* target, size_t cap) {
  size_t i = 0;
  while (source != NULL && source[i] != 0 && i + 1 < cap) {
    target[i] = (unsigned short)(unsigned char)source[i];
    i++;
  }
  target[i] = 0;
}

static void release_user_string(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

static int header_get(cef_request_t* request, const char* name, char* out,
                      size_t capacity) {
  unsigned short wide_name[96];
  cef_string_t cef_name;
  cef_string_userfree_t value;
  size_t i;
  ascii_wide(name, wide_name, 96);
  shim_set_str(&cef_name, wide_name, (int)shim_utf16_length(wide_name));
  value = request->get_header_by_name(request, &cef_name);
  if (value == NULL || value->str == NULL) {
    release_user_string(value);
    out[0] = 0;
    return 1;
  }
  if (value->length + 1 > capacity) {
    release_user_string(value);
    return 0;
  }
  for (i = 0; i < value->length; i++) {
    if (value->str[i] > 0x7f) {
      release_user_string(value);
      return 0;
    }
    out[i] = (char)value->str[i];
  }
  out[i] = 0;
  release_user_string(value);
  return 1;
}

static int header_set(cef_request_t* request, const char* name,
                      const char* value) {
  unsigned short wide_name[96], wide_value[2048];
  cef_string_t cef_name, cef_value;
  if (request->set_header_by_name == NULL) return 0;
  ascii_wide(name, wide_name, 96);
  ascii_wide(value, wide_value, 2048);
  shim_set_str(&cef_name, wide_name, (int)shim_utf16_length(wide_name));
  shim_set_str(&cef_value, wide_value, (int)shim_utf16_length(wide_value));
  request->set_header_by_name(request, &cef_name, &cef_value, 1);
  return 1;
}

int shim_branding_request_is_page(int browser_id) {
  int handle = shim_table_find_by_browser_id(browser_id);
  shim_slot_t* slot = handle != 0 ? shim_slot_get(handle) : NULL;
  return shim_branding_user_agent[0] && !goCefBrandFullOverride() &&
      slot != NULL && shim_kind_is_page(slot->context_kind);
}

static int append_brand(cef_request_t* request, const char* header,
                        const char* fallback, const char* version) {
  char current[1024], next[1400];
  int n;
  if (!header_get(request, header, current, sizeof(current))) return 0;
  if (strstr(current, "Gormlin Chromium") != NULL) return 1;
  n = snprintf(next, sizeof(next), "%s%s\"Gormlin Chromium\";v=\"%s\"",
               current[0] ? current : fallback,
               current[0] ? ", " : ", ", version);
  if (n <= 0 || n >= (int)sizeof(next)) return 0;
  return header_set(request, header, next);
}

static void chromium_full_version(const char* header, const char* fallback,
                                  char* out, size_t capacity) {
  const char* brand = strstr(header, "\"Chromium\"");
  const char* value = brand != NULL ? strstr(brand, ";v=\"") : NULL;
  const char* end = value != NULL ? strchr(value + 4, '"') : NULL;
  size_t length = end != NULL ? (size_t)(end - (value + 4)) : 0;
  if (length == 0 || length >= capacity) {
    snprintf(out, capacity, "%s", fallback);
    return;
  }
  memcpy(out, value + 4, length);
  out[length] = 0;
}

int shim_branding_request_headers(int browser_id, cef_frame_t* frame,
                                  cef_request_t* request, int navigation) {
  int handle;
  shim_slot_t* slot;
  cef_resource_type_t type;
  char version[32], full_version[64], fallback[128], high_entropy[1024];
  const char* cause = NULL;
  (void)frame;
  if (goCefBrandFullOverride() || request == NULL ||
      !shim_branding_user_agent[0]) return 0;
  type = request->get_resource_type != NULL
             ? request->get_resource_type(request) : RT_SUB_RESOURCE;
  if (type == RT_SHARED_WORKER || type == RT_SERVICE_WORKER) return 0;
  handle = shim_table_find_by_browser_id(browser_id);
  slot = shim_slot_get(handle);
  if (slot == NULL || !shim_kind_is_page(slot->context_kind)) return 0;
  snprintf(version, sizeof(version), "%d", CHROME_VERSION_MAJOR);
  snprintf(full_version, sizeof(full_version), "%d.%d.%d.%d",
           CHROME_VERSION_MAJOR, CHROME_VERSION_MINOR,
           CHROME_VERSION_BUILD, CHROME_VERSION_PATCH);
  snprintf(fallback, sizeof(fallback), "\"Chromium\";v=\"%s\"", version);
  if (!header_get(request, "Sec-CH-UA-Full-Version-List", high_entropy,
                  sizeof(high_entropy))) high_entropy[0] = 0;
  if (request->get_header_by_name == NULL || request->set_header_by_name == NULL)
    cause = "request_header_api_unavailable";
  else if (!header_set(request, "User-Agent", shim_branding_user_agent))
    cause = "user_agent_header_update_failed";
  else if (!append_brand(request, "Sec-CH-UA", fallback, version))
    cause = "low_entropy_header_update_failed";
  else if (high_entropy[0] != 0) {
    chromium_full_version(high_entropy, full_version, version,
                         sizeof(version));
    if (!append_brand(request, "Sec-CH-UA-Full-Version-List", "", version))
      cause = "high_entropy_header_update_failed";
  }
  if (cause == NULL) {
    char actual[1024];
    if (!header_get(request, "User-Agent", actual, sizeof(actual)) ||
        strcmp(actual, shim_branding_user_agent) != 0)
      cause = "user_agent_header_readback_mismatch";
  }
  goCefBrandRequestOutcome(browser_id, navigation, cause);
  return cause == NULL ? 1 : -1;
}
