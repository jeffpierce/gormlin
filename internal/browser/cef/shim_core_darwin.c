//go:build darwin

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_display_loader.h"
#include "shim_keychain_darwin.h"
#include "shim_signal.h"

#include <crt_externs.h>
#include <dlfcn.h>
#include <errno.h>
#include <stdio.h>

extern int shim_utf16_to_utf8(const unsigned short*, int, char*, int);
extern int shim_utf8_to_utf16(const char*, unsigned short*, int);

fp_execute_process_t p_cef_execute_process;
fp_api_hash_t p_cef_api_hash;
fp_initialize_t p_cef_initialize;
fp_plain_t p_cef_shutdown;
fp_command_id_t p_cef_id_for_command_id_name;
fp_plain_t p_cef_do_message_loop_work;
fp_register_scheme_handler_factory_t p_cef_register_scheme_handler_factory;
fp_create_browser_sync_t p_cef_browser_host_create_browser_sync;
fp_create_request_context_t p_cef_request_context_create_context;
fp_create_window_t p_cef_window_create_top_level;
fp_create_browser_view_t p_cef_browser_view_create;
fp_get_browser_view_t p_cef_browser_view_get_for_browser;
cef_v8value_t* (*p_cef_v8value_create_function)(const cef_string_t*, cef_v8handler_t*);
cef_v8value_t* (*p_cef_v8value_create_string)(const cef_string_t*);
cef_v8value_t* (*p_cef_v8value_create_undefined)(void);
cef_v8value_t* (*p_cef_v8value_create_int)(int32_t);
cef_v8value_t* (*p_cef_v8value_create_double)(double);
cef_v8context_t* (*p_cef_v8context_get_current_context)(void);
cef_shared_process_message_builder_t* (*p_cef_shared_message_builder_create)(
    const cef_string_t*, size_t);
fp_string_userfree_free_t p_cef_string_userfree_utf16_free;
fp_process_message_create_t p_cef_process_message_create;
fp_display_nearest_point_t p_cef_display_get_nearest_point;
fp_display_primary_t p_cef_display_get_primary;
cef_app_t* g_app;

int g_pending_handle;

static char g_release_dir[4096];
static unsigned int g_last_error;

unsigned int shim_last_error(void) { return g_last_error; }

void shim_set_str(cef_string_t* out, const unsigned short* value, int len) {
  memset(out, 0, sizeof(*out));
  if (value != NULL && len > 0) {
    out->str = (void*)value;
    out->length = (size_t)len;
  }
}

#define LOAD(name, type) p_##name = (type)dlsym(lib, #name)
static int load_cef(const unsigned short* dir, int len) {
  char path[4608];
  void* lib;
  int n;
  if (len <= 0 || shim_utf16_to_utf8(dir, len, g_release_dir,
                                    sizeof(g_release_dir)) < 0) return -1002;
  n = snprintf(path, sizeof(path), "%s/Chromium Embedded Framework.framework/"
               "Chromium Embedded Framework", g_release_dir);
  if (n < 0 || (size_t)n >= sizeof(path))
    return -1002;
  lib = dlopen(path, RTLD_NOW | RTLD_GLOBAL);
  if (lib == NULL) { g_last_error = (unsigned int)errno; return -1000; }
  LOAD(cef_execute_process, fp_execute_process_t);
  LOAD(cef_api_hash, fp_api_hash_t);
  LOAD(cef_initialize, fp_initialize_t);
  LOAD(cef_shutdown, fp_plain_t);
  LOAD(cef_id_for_command_id_name, fp_command_id_t);
  LOAD(cef_do_message_loop_work, fp_plain_t);
  LOAD(cef_register_scheme_handler_factory,
       fp_register_scheme_handler_factory_t);
  LOAD(cef_browser_host_create_browser_sync, fp_create_browser_sync_t);
  LOAD(cef_request_context_create_context, fp_create_request_context_t);
  LOAD(cef_window_create_top_level, fp_create_window_t);
  LOAD(cef_browser_view_create, fp_create_browser_view_t);
  LOAD(cef_browser_view_get_for_browser, fp_get_browser_view_t);
  p_cef_v8value_create_function = (void*)dlsym(lib, "cef_v8_value_create_function");
  p_cef_v8value_create_string = (void*)dlsym(lib, "cef_v8_value_create_string");
  p_cef_v8value_create_undefined = (void*)dlsym(lib, "cef_v8_value_create_undefined");
  p_cef_v8value_create_int = (void*)dlsym(lib, "cef_v8_value_create_int");
  p_cef_v8value_create_double = (void*)dlsym(lib, "cef_v8_value_create_double");
  p_cef_v8context_get_current_context = (void*)dlsym(lib, "cef_v8_context_get_current_context");
  p_cef_shared_message_builder_create = (void*)
      dlsym(lib, "cef_shared_process_message_builder_create");
  LOAD(cef_string_userfree_utf16_free, fp_string_userfree_free_t);
  LOAD(cef_process_message_create, fp_process_message_create_t);
  LOAD(cef_display_get_nearest_point, fp_display_nearest_point_t);
  LOAD(cef_display_get_primary, fp_display_primary_t);
  LOAD(cef_dictionary_value_create, cef_dictionary_value_t* (*)(void));
  LOAD(cef_parse_json_buffer, void*);
  p_cef_value_create = (cef_value_t* (*)(void))(void*)dlsym(lib, "cef_value_create");
  /* As on Windows (shim_core_optional_windows.c): favicons, the page
   * permission sweep and extension browsers read CEF string lists. */
  LOAD(cef_string_list_alloc, fp_string_list_alloc_t);
  LOAD(cef_string_list_append, fp_string_list_append_t);
  LOAD(cef_string_list_free, fp_string_list_free_t);
  LOAD(cef_string_list_size, fp_string_list_size_t);
  LOAD(cef_string_list_value, fp_string_list_value_t);
  if (!p_cef_api_hash || !p_cef_execute_process || !p_cef_initialize || !p_cef_shutdown || !p_cef_id_for_command_id_name ||
      !p_cef_do_message_loop_work || !p_cef_register_scheme_handler_factory ||
      !p_cef_request_context_create_context || !p_cef_window_create_top_level ||
      !p_cef_browser_view_create || !p_cef_browser_view_get_for_browser ||
      !p_cef_v8value_create_function || !p_cef_v8value_create_string ||
      !p_cef_v8value_create_undefined || !p_cef_v8context_get_current_context ||
      !p_cef_shared_message_builder_create ||
      !p_cef_string_userfree_utf16_free || !p_cef_process_message_create)
    return -1001;
  return 0;
}

int shim_verify_cef_api_hash(void) {
  const char* actual = p_cef_api_hash ? p_cef_api_hash(CEF_API_VERSION, 0) : NULL;
  if (actual == NULL || strcmp(actual, CEF_API_HASH_PLATFORM) != 0) {
    fprintf(stderr, "CEF_API_HASH|version=%d|actual=%s|expected=%s\n",
            CEF_API_VERSION, actual ? actual : "<null>", CEF_API_HASH_PLATFORM);
    return 0;
  }
  return 1;
}

static cef_main_args_t main_args(void) {
  cef_main_args_t args;
  args.argc = *_NSGetArgc();
  args.argv = *_NSGetArgv();
  return args;
}

static int is_helper(const cef_main_args_t* args) {
  int i;
  for (i = 1; i < args->argc; i++)
    if (strncmp(args->argv[i], "--type=", 7) == 0) return 1;
  return strstr(args->argv[0], " Helper") != NULL;
}

/* The Chromium sandbox on macOS. Since M138 CEF ships its seatbelt support as
 * Libraries/libcef_sandbox.dylib inside the framework bundle. Each helper must
 * dlopen it and call cef_sandbox_initialize(argc, argv) BEFORE the framework
 * itself is loaded (chromiumembedded.github.io/cef/sandbox_setup;
 * tests/cefsimple/process_helper_mac.cc). The returned context lives for the
 * whole helper process, so it is never destroyed. */
typedef void* (*fp_sandbox_initialize_t)(int argc, char** argv);
static void* g_sandbox_context;

/* Returns 0 once this helper is inside its sandbox. Any failure is written to
 * stderr with its cause and returned as nonzero: a helper that cannot enter
 * its sandbox must not go on to run web content. */
static int init_helper_sandbox(const cef_main_args_t* args) {
  char path[4608];
  void* lib;
  fp_sandbox_initialize_t init;
  int n = snprintf(path, sizeof(path),
                   "%s/Chromium Embedded Framework.framework/Libraries/"
                   "libcef_sandbox.dylib", g_release_dir);
  if (n < 0 || (size_t)n >= sizeof(path)) {
    fprintf(stderr, "CEF_SANDBOX|helper|outcome=refused|cause=path_too_long\n");
    return -1;
  }
  lib = dlopen(path, RTLD_NOW | RTLD_LOCAL);
  if (lib == NULL) {
    const char* err = dlerror();
    g_last_error = (unsigned int)errno;
    fprintf(stderr, "CEF_SANDBOX|helper|outcome=refused|cause=load_failed|error=%s\n",
            err ? err : "unknown");
    return -1;
  }
  init = (fp_sandbox_initialize_t)dlsym(lib, "cef_sandbox_initialize");
  if (init == NULL) {
    fprintf(stderr, "CEF_SANDBOX|helper|outcome=refused|cause=symbol_missing\n");
    return -1;
  }
  g_sandbox_context = init(args->argc, args->argv);
  if (g_sandbox_context == NULL) {
    fprintf(stderr, "CEF_SANDBOX|helper|outcome=refused|cause=initialize_failed\n");
    return -1;
  }
  return 0;
}

int shim_bootstrap(const unsigned short* release_dir, int len) {
  cef_main_args_t args = main_args();
  int rc;
  if (is_helper(&args)) {
    if (len <= 0 || shim_utf16_to_utf8(release_dir, len, g_release_dir,
                                       sizeof(g_release_dir)) < 0) return -1002;
    /* rc >= 0 tells the Go caller this process is a finished CEF subprocess,
     * so a helper that could not sandbox itself exits with status 1 instead
     * of loading the framework (cef.Bootstrap's return contract). */
    if (init_helper_sandbox(&args) != 0) return 1;
  }
  rc = load_cef(release_dir, len);
  if (rc != 0) return rc;
  if (!shim_verify_cef_api_hash()) return -1004;
  g_app = (cef_app_t*)shim_rc_new(sizeof(*g_app));
  if (g_app == NULL) return -1003;
  g_app->get_browser_process_handler = shim_app_get_browser_process_handler;
  g_app->get_render_process_handler = shim_read_get_render_process_handler;
  g_app->on_register_custom_schemes = shim_home_on_register_custom_schemes;
  g_app->on_before_command_line_processing =
      shim_app_on_before_command_line_processing;
  args = main_args();
  if (!is_helper(&args)) return -1;
  g_app->base.add_ref(&g_app->base);
  return p_cef_execute_process(&args, g_app, NULL);
}

static int set_path(cef_string_t* out, const char* path) {
  unsigned short units[4096];
  int n = shim_utf8_to_utf16(path, units, 4096);
  if (n < 0) return 0;
  /* CEF settings retain these strings after shim_start returns. The CEF
   * string_set function must copy; obtain it from the loaded framework. */
  typedef int (*string_set_t)(const unsigned short*, size_t, cef_string_t*, int);
  string_set_t set = (string_set_t)dlsym(RTLD_DEFAULT,
                                       "cef_string_utf16_set");
  return set != NULL && set(units, (size_t)n, out, 1);
}

int shim_start(const unsigned short* content, int content_len,
               const unsigned short* root, int root_len,
               const unsigned short* shell, int shell_len,
               const unsigned short* log_file, int log_len) {
  if (p_cef_initialize == NULL || p_cef_shutdown == NULL) return -1001;
  cef_settings_t settings;
  cef_main_args_t args = main_args();
  char helper[4608], framework[4608], bundle[4096];
  int helper_len, framework_len;
  const char* suffix = "/Contents/Frameworks";
  size_t release_len = strlen(g_release_dir), suffix_len = strlen(suffix);
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  /* no_sandbox stays 0: every helper enters the Chromium sandbox in
   * shim_bootstrap before the framework loads. */
  settings.log_severity = LOGSEVERITY_WARNING;
  settings.remote_debugging_port = 0;
  settings.windowless_rendering_enabled = 1; /* web_fetch's offscreen browsers need it at init */
  settings.external_message_pump = 1;
  settings.multi_threaded_message_loop = 0;
  /* The global cache path is the persistent content profile. CEF ignores the
   * per-request-context preference flag when its path matches this setting. */
  /* CEF Chrome bootstrap always persists user preferences. */
  if (release_len <= suffix_len ||
      strcmp(g_release_dir + release_len - suffix_len, suffix) != 0)
    return -5;
  helper_len = snprintf(helper, sizeof(helper),
      "%s/Gormlin Helper.app/Contents/MacOS/Gormlin Helper", g_release_dir);
  framework_len = snprintf(framework, sizeof(framework),
      "%s/Chromium Embedded Framework.framework", g_release_dir);
  if (helper_len < 0 || (size_t)helper_len >= sizeof(helper) ||
      framework_len < 0 || (size_t)framework_len >= sizeof(framework)) return -5;
  memcpy(bundle, g_release_dir, release_len - suffix_len);
  bundle[release_len - suffix_len] = 0;
  if (!set_path(&settings.browser_subprocess_path, helper) ||
      !set_path(&settings.framework_dir_path, framework) ||
      !set_path(&settings.main_bundle_path, bundle)) return -5;
  shim_set_str(&settings.cache_path, content, content_len);
  shim_set_str(&settings.root_cache_path, root, root_len);
  shim_set_str(&settings.log_file, log_file, log_len);
  shim_branding_settings(&settings);
  shim_apply_keychain_names(&settings);
  if (!shim_mac_app_init()) return -6;
  g_app->base.add_ref(&g_app->base);
  shim_signal_capture();
  goCefInitializeEntering(shim_lifecycle_epoch);
  int initialized = p_cef_initialize(&args, &settings, g_app, NULL);
  shim_signal_restore();
  if (!initialized) return -2;
  shim_lifecycle_initialized();
  shim_branding_started();
  if (!shim_contexts_start(content, content_len, shell, shell_len)) return -4;
  if (!shim_home_register()) return -3;
  shim_mac_app_activate();
  return 0;
}

void shim_do_work(void) { p_cef_do_message_loop_work(); }

int shim_signals_replaced(void) { return shim_signal_restored(); }
