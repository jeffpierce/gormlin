//go:build windows

/* Optional libcef exports, loaded beside the required ones in shim_core.c.
 * Split out of shim_core.c to keep that file at the 300-line limit. A missing
 * optional export leaves its pointer NULL; each user checks it and reports the
 * exact cause (the display calls fall back to the primary monitor in the
 * geometry code; cef_dictionary_value_create makes browser creation fail with
 * webmcp_*_unavailable rather than create a browser without its extra_info). */

#include "shim_internal.h"
#include "shim_webrtc.h"
#include "shim_display_loader.h"
#include "shim_proxy_relay.h"

fp_display_nearest_point_t p_cef_display_get_nearest_point = NULL;
fp_display_primary_t p_cef_display_get_primary = NULL;

void shim_core_load_optional(HMODULE m) {
  p_cef_display_get_nearest_point = (fp_display_nearest_point_t)(void*)
      GetProcAddress(m, "cef_display_get_nearest_point");
  p_cef_display_get_primary = (fp_display_primary_t)(void*)
      GetProcAddress(m, "cef_display_get_primary");
  p_cef_dictionary_value_create = (cef_dictionary_value_t* (*)(void))(void*)
      GetProcAddress(m, "cef_dictionary_value_create");
  p_cef_value_create = (cef_value_t* (*)(void))(void*)
      GetProcAddress(m, "cef_value_create");
  p_cef_post_task = (int (*)(cef_thread_id_t, struct _cef_task_t*))(void*)
      GetProcAddress(m, "cef_post_task");
  p_cef_post_delayed_task = (int (*)(cef_thread_id_t, struct _cef_task_t*, int64_t))(void*)
      GetProcAddress(m, "cef_post_delayed_task");
  p_cef_request_create = (cef_request_t* (*)(void))(void*)
      GetProcAddress(m, "cef_request_create");
  p_cef_urlrequest_create = (void*)GetProcAddress(m, "cef_urlrequest_create");
  p_cef_string_list_alloc = (fp_string_list_alloc_t)(void*)
      GetProcAddress(m, "cef_string_list_alloc");
  p_cef_string_list_append = (fp_string_list_append_t)(void*)
      GetProcAddress(m, "cef_string_list_append");
  p_cef_string_list_free = (fp_string_list_free_t)(void*)
      GetProcAddress(m, "cef_string_list_free");
  p_cef_string_list_size = (fp_string_list_size_t)(void*)
      GetProcAddress(m, "cef_string_list_size");
  p_cef_string_list_value = (fp_string_list_value_t)(void*)
      GetProcAddress(m, "cef_string_list_value");
}
