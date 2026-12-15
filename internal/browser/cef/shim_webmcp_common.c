//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_slot_state.h"
#include "shim_webmcp_go.h"

#ifndef GORMLIN_CEF_NATIVE_CHILD
cef_dictionary_value_t* (*p_cef_dictionary_value_create)(void);

static unsigned short* g_script = NULL;
static int g_script_len = 0;
#endif

static const struct {
  const char* name;
  int cap;
} k_types[] = {
    {"hello", WEBMCP_CAP_SMALL},       {"rejected", WEBMCP_CAP_SMALL},
    {"navigating", WEBMCP_CAP_SMALL},  {"interaction", WEBMCP_CAP_SMALL},
    {"tools", WEBMCP_CAP_TOOLS},       {"result", WEBMCP_CAP_RESULT},
};

int shim_webmcp_ascii_equals(const unsigned short* text, int length, const char* ascii) {
  int i, n = (int)strlen(ascii);
  if (text == NULL || length != n) return 0;
  for (i = 0; i < n; i++)
    if (text[i] != (unsigned short)(unsigned char)ascii[i]) return 0;
  return 1;
}

int shim_webmcp_type_cap(const unsigned short* type, int length) {
  size_t i;
  for (i = 0; i < sizeof(k_types) / sizeof(k_types[0]); i++)
    if (shim_webmcp_ascii_equals(type, length, k_types[i].name)) return k_types[i].cap;
  return -1;
}

#ifndef GORMLIN_CEF_NATIVE_CHILD
int shim_webmcp_set_script(const unsigned short* script, int length) {
  unsigned short* copy;
  if (script == NULL || length <= 0 || length > WEBMCP_CAP_SCRIPT) return 0;
  copy = (unsigned short*)malloc((size_t)length * sizeof(unsigned short));
  if (copy == NULL) return 0;
  memcpy(copy, script, (size_t)length * sizeof(unsigned short));
  free(g_script);
  g_script = copy;
  g_script_len = length;
  return 1;
}

int shim_webmcp_handle_for_browser(int browser_id) {
  return shim_table_find_by_browser_id(browser_id);
}

/* The extra_info CEF carries to the renderer's on_browser_created. A NULL
 * return means the browser cannot be created honestly (the shell would lose its
 * channel; a page would lose WebMCP), so callers fail the creation with the
 * cause rather than create it without. */
cef_dictionary_value_t* shim_webmcp_extra_info(int kind) {
  cef_dictionary_value_t* dict;
  cef_string_t key, value;
  if (p_cef_dictionary_value_create == NULL) return NULL;
  if (kind == WEBMCP_KIND_PAGE && g_script == NULL) return NULL;
  dict = p_cef_dictionary_value_create();
  if (dict == NULL) return NULL;
  shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_kind"), 12);
  if (!dict->set_int(dict, &key, kind)) goto fail;
  if (kind == WEBMCP_KIND_PAGE) {
    shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_script"), 14);
    shim_set_str(&value, g_script, g_script_len);
    if (!dict->set_string(dict, &key, &value)) goto fail;
    const char* suffix = strstr(shim_branding_user_agent, " Gormlin/");
    unsigned short empty[1] = {0};
    shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_brand_enabled"), 21);
    if (!dict->set_int(dict, &key, shim_branding_page_enabled && suffix != NULL))
      goto fail;
    shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_brand_suffix"), 20);
    if (suffix != NULL) {
      unsigned short wide[128];
      size_t i, n = strlen(suffix);
      if (n >= sizeof(wide) / sizeof(wide[0])) goto fail;
      for (i = 0; i < n; i++) wide[i] = (unsigned char)suffix[i];
      shim_set_str(&value, wide, (int)n);
    } else {
      shim_set_str(&value, empty, 0);
    }
    if (!dict->set_string(dict, &key, &value)) goto fail;
  }
  return dict;
fail:
  dict->base.release(&dict->base);
  return NULL;
}

/* The creation sites' form: on failure the half-made handle is freed and the
 * exact cause is recorded for shim_creation_error. */
cef_dictionary_value_t* shim_webmcp_extra_or_fail(int kind, int handle) {
  cef_dictionary_value_t* extra = shim_webmcp_extra_info(kind);
  if (extra == NULL) {
    shim_table_free(handle);
    shim_creation_fail(kind == WEBMCP_KIND_PAGE ? "webmcp_page_script_unavailable"
                                                 : "webmcp_shell_extra_info_unavailable");
  }
  return extra;
}

#endif
