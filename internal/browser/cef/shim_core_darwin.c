//go:build darwin

#include "shim_internal.h"
#include "shim_webrtc.h"
#include "shim_branding.h"
#include "shim_display_loader.h"
#include "shim_keychain_darwin.h"
#include "shim_signal.h"
#include "shim_proxy_relay.h"

#include <crt_externs.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <sys/types.h>
#include <unistd.h>

/* libsystem_sandbox. Not in the public SDK header, but it is how Chromium
 * itself asks whether a process is inside Seatbelt: sandbox/mac/seatbelt.cc
 * Seatbelt::IsSandboxed() returns sandbox_check(getpid(), NULL, 0), which is
 * 1 inside a sandbox and 0 outside. */
int sandbox_check(pid_t pid, const char* operation, int type, ...);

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
  p_cef_value_create = (cef_value_t* (*)(void))(void*)dlsym(lib, "cef_value_create");
  LOAD(cef_request_create, void*);
  LOAD(cef_urlrequest_create, void*);
  LOAD(cef_post_task, int (*)(cef_thread_id_t, struct _cef_task_t*));
  LOAD(cef_post_delayed_task, int (*)(cef_thread_id_t, struct _cef_task_t*, int64_t));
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

/* A process is a CEF helper when Chromium would read a --type switch in its
 * argv (shim_chromium_switch: the same prefixes, terminator and trimming as
 * base::CommandLine), or when its executable is one of the packaged helper
 * executables. The helper test matches the executable's BASENAME exactly,
 * never a substring of the path: an app installed under a folder whose name
 * contains " Helper" is still the app. Names are build-macos.sh's helper
 * variants ("Gormlin Helper" plus each CEF_HELPER_APP_SUFFIXES suffix). */
static const char* const kHelperExecutables[] = {
    "Gormlin Helper", "Gormlin Helper (Alerts)", "Gormlin Helper (GPU)",
    "Gormlin Helper (Plugin)", "Gormlin Helper (Renderer)"};

int shim_helper_argv(int argc, char** argv) {
  char scratch[8];
  const char* base;
  size_t i;
  if (argc <= 0 || argv == NULL) return 0;
  if (shim_chromium_switch(argc, argv, "type", scratch, sizeof(scratch)) > 0)
    return 1;
  if (argv[0] == NULL) return 0;
  base = strrchr(argv[0], '/');
  base = base != NULL ? base + 1 : argv[0];
  for (i = 0; i < sizeof(kHelperExecutables) / sizeof(kHelperExecutables[0]); i++)
    if (strcmp(base, kHelperExecutables[i]) == 0) return 1;
  return 0;
}

static int is_helper(const cef_main_args_t* args) {
  return shim_helper_argv(args->argc, args->argv);
}

/* The Go process gate asks the same question with the same function, before
 * its own preflight, so a helper is never mistaken for the app on any path
 * (cmd/gormlin/cefchild_darwin.go). */
int shim_is_helper_process(void) {
  cef_main_args_t args = main_args();
  return is_helper(&args);
}

static int is_ascii_space(char c) {
  return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' ||
         c == '\r';
}

/* Reads switch `name` (no prefix) the way Chromium's base::CommandLine reads
 * this same argv on POSIX (base/command_line.cc AppendSwitchesAndArguments,
 * IsSwitch): each entry is trimmed of ASCII whitespace, a bare "--" ends
 * switch parsing, a switch starts with "--" or "-" (longest first), its key
 * runs to the first '=', and a repeated key keeps its LAST value. The sandbox
 * decision must use Chromium's reading, or the shim could exempt a launch
 * Chromium then runs as a different process type. Writes the value Chromium
 * would see to out ("" when absent, valueless or longer than cap) and returns
 * how many times the switch occurs. is_helper stays deliberately broader. */
int shim_chromium_switch(int argc, char** argv, const char* name, char* out,
                         int cap_arg) {
  size_t name_len = strlen(name);
  size_t cap = cap_arg > 0 ? (size_t)cap_arg : 0;
  int i, count = 0;
  if (cap > 0) out[0] = 0;
  for (i = 1; i < argc; i++) {
    const char* s = argv[i];
    const char *end, *eq;
    size_t len, prefix, key_len;
    if (s == NULL) continue;
    while (*s != 0 && is_ascii_space(*s)) s++;
    end = s + strlen(s);
    while (end > s && is_ascii_space(end[-1])) end--;
    len = (size_t)(end - s);
    if (len == 2 && s[0] == '-' && s[1] == '-') break;
    prefix = (len >= 2 && s[0] == '-' && s[1] == '-') ? 2
             : (len >= 1 && s[0] == '-')              ? 1
                                                      : 0;
    if (prefix == 0 || prefix == len) continue;
    eq = memchr(s, '=', len);
    key_len = (eq != NULL ? (size_t)(eq - s) : len) - prefix;
    if (key_len != name_len || strncmp(s + prefix, name, name_len) != 0)
      continue;
    count++;
    if (cap > 0) {
      size_t value_len = eq != NULL ? (size_t)(end - (eq + 1)) : 0;
      if (value_len >= cap) value_len = 0;
      if (value_len > 0) memcpy(out, eq + 1, value_len);
      out[value_len] = 0;
    }
  }
  return count;
}

static int chromium_switch(const cef_main_args_t* args, const char* name,
                           char* out, size_t cap) {
  return shim_chromium_switch(args->argc, args->argv, name, out, (int)cap);
}

/* Chromium's own policy decides which helper types run without Seatbelt
 * (sandbox/policy/sandbox_type.cc SandboxTypeFromCommandLine). Of the types a
 * CEF app launches, that is only a utility whose --service-sandbox-type is
 * "none". The switches that turn a sandbox off by override (--no-sandbox,
 * --disable-gpu-sandbox) are deliberately NOT exemptions: a renderer, GPU or
 * sandboxed-utility helper that is not inside Seatbelt refuses. A repeated
 * --type or --service-sandbox-type is ambiguous and never exempt. */
static int helper_sandbox_exempt(int type_count, const char* type,
                                 int service_count, const char* service) {
  return type_count == 1 && service_count == 1 &&
         strcmp(type, "utility") == 0 && strcmp(service, "none") == 0;
}

/* The Chromium sandbox on macOS. Since M138 CEF ships its seatbelt support as
 * Libraries/libcef_sandbox.dylib inside the framework bundle. Each helper must
 * dlopen it and call cef_sandbox_initialize(argc, argv) BEFORE the framework
 * itself is loaded (chromiumembedded.github.io/cef/sandbox_setup;
 * tests/cefsimple/process_helper_mac.cc). The returned context lives for the
 * whole helper process, so it is never destroyed. */
typedef void* (*fp_sandbox_initialize_t)(int argc, char** argv);
static void* g_sandbox_context;

/* Returns 0 once this helper may load the framework: sandbox_check proves it
 * is inside Seatbelt, or Chromium's policy runs its type unsandboxed. A
 * non-NULL context from cef_sandbox_initialize is NOT that proof: it also
 * comes back for a helper the browser started without a --seatbelt-client
 * handoff (observed 2026-12-07 on 0.1.1759+cd80fc0a: a hand-run
 * `Gormlin Helper --type=renderer` went on into the framework). Anything else
 * writes a CEF_SANDBOX refusal and returns nonzero, so the helper exits
 * before any web content runs.
 *
 * Every outcome writes one receipt line to stderr AND to the --log-file CEF
 * handed this helper (cef.log): a Finder-launched app keeps no stderr. The log
 * is opened before the sandbox applies, so the profile never has to grant it. */
static int init_helper_sandbox(const cef_main_args_t* args) {
  char path[4608], line[1536], type[64], service[64], log_file[4096], scratch[8];
  int type_count = chromium_switch(args, "type", type, sizeof(type));
  int service_count = chromium_switch(args, "service-sandbox-type", service,
                                      sizeof(service));
  int seatbelt_client =
      chromium_switch(args, "seatbelt-client", scratch, sizeof(scratch)) > 0;
  int exempt = helper_sandbox_exempt(type_count, type, service_count, service);
  int ambiguous = type_count > 1 || service_count > 1;
  const char* cause = NULL;
  const char* error = "";
  const char* outcome;
  void* lib = NULL;
  fp_sandbox_initialize_t init = NULL;
  int log_fd = -1, observed, n;
  if (chromium_switch(args, "log-file", log_file, sizeof(log_file)) > 0 &&
      log_file[0] != 0)
    log_fd = open(log_file, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0600);
  n = snprintf(path, sizeof(path),
               "%s/Chromium Embedded Framework.framework/Libraries/"
               "libcef_sandbox.dylib", g_release_dir);
  if (n < 0 || (size_t)n >= sizeof(path)) {
    cause = "path_too_long";
  } else if ((lib = dlopen(path, RTLD_NOW | RTLD_LOCAL)) == NULL) {
    const char* err = dlerror();
    g_last_error = (unsigned int)errno;
    cause = "load_failed";
    error = err ? err : "unknown";
  } else if ((init = (fp_sandbox_initialize_t)dlsym(
                  lib, "cef_sandbox_initialize")) == NULL) {
    cause = "symbol_missing";
  } else if ((g_sandbox_context = init(args->argc, args->argv)) == NULL) {
    cause = "initialize_failed";
  }
  observed = sandbox_check(getpid(), NULL, 0);
  if (cause == NULL && !exempt && observed != 1)
    cause = ambiguous         ? "ambiguous_switches"
            : seatbelt_client ? "not_sandboxed_after_initialize"
                              : "no_seatbelt_client";
  if (cause != NULL) outcome = "refused";
  else if (observed == 1) outcome = "entered";
  else { outcome = "exempt"; cause = "service_sandbox_type_none"; }
  n = snprintf(line, sizeof(line),
               "CEF_SANDBOX|helper|outcome=%s|cause=%s|type=%s|"
               "service_sandbox_type=%s|type_switches=%d|"
               "service_sandbox_type_switches=%d|seatbelt_client=%d|"
               "observed=%d|pid=%d|error=%s\n",
               outcome, cause ? cause : "", type, service, type_count,
               service_count, seatbelt_client, observed, (int)getpid(), error);
  if (n > 0) {
    size_t len = (size_t)n < sizeof(line) ? (size_t)n : sizeof(line) - 1;
    fputs(line, stderr);
    if (log_fd >= 0) (void)write(log_fd, line, len);
  }
  if (log_fd >= 0) close(log_fd);
  return strcmp(outcome, "refused") == 0 ? -1 : 0;
}

int shim_bootstrap(const unsigned short* release_dir, int len) {
  cef_main_args_t args = main_args();
  int rc;
  if (is_helper(&args)) {
    if (len <= 0 || shim_utf16_to_utf8(release_dir, len, g_release_dir,
                                       sizeof(g_release_dir)) < 0) return -1002;
    /* rc >= 0 tells the Go caller this process is a finished CEF subprocess,
     * so a helper that could not sandbox itself exits with
     * SHIM_HELPER_EXIT_SANDBOX_REFUSED instead of loading the framework
     * (cef.Bootstrap's return contract; the host names that code in its
     * cef.renderer.terminated receipt, helper_exit.go). */
    char rules[64];
    if (chromium_switch(&args, SHIM_RTC_SWITCH, rules, sizeof(rules)) > 0)
      (void)shim_rtc_shared_open(rules);
    if (init_helper_sandbox(&args) != 0)
      return SHIM_HELPER_EXIT_SANDBOX_REFUSED;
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
  shim_rtc_shared_create();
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
