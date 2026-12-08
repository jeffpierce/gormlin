//go:build windows

/* DLL loading, process bootstrap, cef_initialize,
 * and per-browser window lifecycle (create/bounds/show/close/shutdown). See
 * shim.h for the contract. Grown from the trusted-input spike
 * (single g_browser/g_hwnd,
 * top-level window) into a handle-table, parent-embedded shape: shim_start
 * no longer creates any window, and every browser-affecting call takes a
 * handle instead of touching a process-wide global. */

#include "shim_internal.h"
#include "include/cef_version.h"
#include "include/cef_version_info.h"
#include "shim_branding.h"
#include "shim_display_loader.h"
#include "shim_content_close_windows.h"
#include "shim_child_process_windows.h"
#include "shim_secure_capture.h"
#include <stdio.h>

void shim_page_stack_visibility(int handle, HWND hwnd, int show);
void shim_page_stack_reconcile(void);

fp_execute_process_t p_cef_execute_process = NULL;
fp_api_hash_t p_cef_api_hash = NULL;
fp_initialize_t p_cef_initialize = NULL;
fp_plain_t p_cef_shutdown = NULL;
fp_command_id_t p_cef_id_for_command_id_name;
fp_plain_t p_cef_do_message_loop_work = NULL;
fp_register_scheme_handler_factory_t p_cef_register_scheme_handler_factory = NULL;
fp_create_browser_sync_t p_cef_browser_host_create_browser_sync = NULL;
fp_create_request_context_t p_cef_request_context_create_context = NULL;
fp_create_window_t p_cef_window_create_top_level = NULL;
fp_create_browser_view_t p_cef_browser_view_create = NULL;
fp_get_browser_view_t p_cef_browser_view_get_for_browser = NULL;
cef_v8value_t* (*p_cef_v8value_create_function)(const cef_string_t*, cef_v8handler_t*) = NULL;
cef_v8value_t* (*p_cef_v8value_create_string)(const cef_string_t*) = NULL;
cef_v8value_t* (*p_cef_v8value_create_undefined)(void) = NULL;
cef_v8value_t* (*p_cef_v8value_create_int)(int32_t) = NULL;
cef_v8value_t* (*p_cef_v8value_create_double)(double) = NULL;
cef_v8context_t* (*p_cef_v8context_get_current_context)(void) = NULL;
cef_shared_process_message_builder_t* (*p_cef_shared_message_builder_create)(
    const cef_string_t*, size_t) = NULL;
fp_string_userfree_free_t p_cef_string_userfree_utf16_free = NULL;
fp_process_message_create_t p_cef_process_message_create = NULL;
cef_app_t* g_app = NULL;


int g_pending_handle = 0;

static unsigned int g_last_err = 0;

/* bootstrap.exe owns SandboxInterfaceInfo for the lifetime of RunWinMain.
 * Do not free it, copy it, or put a Go pointer in the native structure. */
static void* g_windows_sandbox;
static int g_windows_standalone_witness;

void shim_set_windows_sandbox(void* sandbox) { g_windows_sandbox = sandbox; }
void shim_allow_windows_standalone_witness(void) { g_windows_standalone_witness = 1; }
int shim_windows_sandbox_enabled(void) { return g_windows_sandbox != NULL; }

unsigned int shim_last_error(void) { return g_last_err; }

void shim_set_str(cef_string_t* out, const unsigned short* s, int n) {
  memset(out, 0, sizeof(*out));
  if (s != NULL && n > 0) {
    out->str = (void*)s; /* cef_char16_t* — same 16-bit width */
    out->length = (size_t)n;
    out->dtor = NULL; /* static view: cef_string_clear skips NULL dtors */
  }
}

/* --- bootstrap / initialize --- */

void shim_core_load_optional(HMODULE m);

static int load_cef(const unsigned short* dir, int dir_len) {
  WCHAR dirw[1024];
  WCHAR path[1100];
  int i;
  if (dir_len <= 0 || dir_len > 1000) return -1002;
  for (i = 0; i < dir_len; i++) dirw[i] = (WCHAR)dir[i];
  dirw[dir_len] = 0;
  /* Let libcef.dll's own imports (chrome_elf.dll etc.) resolve from its dir. */
  SetDllDirectoryW(dirw);
  wsprintfW(path, L"%s\\libcef.dll", dirw);
  HMODULE m = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
  if (m == NULL) {
    g_last_err = GetLastError();
    return -1000;
  }
  /* GetProcAddress returns FARPROC (a fixed no-arg signature); the extra
   * cast through void* is the standard idiom to reinterpret it as our real
   * function-pointer typedefs without a -Wcast-function-type warning. */
  p_cef_execute_process =
      (fp_execute_process_t)(void*)GetProcAddress(m, "cef_execute_process");
  p_cef_api_hash = (fp_api_hash_t)(void*)GetProcAddress(m, "cef_api_hash");
  p_cef_initialize = (fp_initialize_t)(void*)GetProcAddress(m, "cef_initialize");
  p_cef_shutdown = (fp_plain_t)(void*)GetProcAddress(m, "cef_shutdown");
  p_cef_id_for_command_id_name=(fp_command_id_t)(void*)GetProcAddress(m, "cef_id_for_command_id_name");
  p_cef_do_message_loop_work =
      (fp_plain_t)(void*)GetProcAddress(m, "cef_do_message_loop_work");
  p_cef_register_scheme_handler_factory =
      (fp_register_scheme_handler_factory_t)(void*)GetProcAddress(
          m, "cef_register_scheme_handler_factory");
  p_cef_browser_host_create_browser_sync = (fp_create_browser_sync_t)(void*)
      GetProcAddress(m, "cef_browser_host_create_browser_sync");
  p_cef_request_context_create_context = (fp_create_request_context_t)(void*)
      GetProcAddress(m, "cef_request_context_create_context");
  p_cef_window_create_top_level = (fp_create_window_t)(void*)
      GetProcAddress(m, "cef_window_create_top_level");
  p_cef_browser_view_create = (fp_create_browser_view_t)(void*)
      GetProcAddress(m, "cef_browser_view_create");
  p_cef_browser_view_get_for_browser = (fp_get_browser_view_t)(void*)
      GetProcAddress(m, "cef_browser_view_get_for_browser");
  p_cef_v8value_create_function = (void*)
      GetProcAddress(m, "cef_v8_value_create_function");
  p_cef_v8value_create_string = (void*)
      GetProcAddress(m, "cef_v8_value_create_string");
  p_cef_v8value_create_undefined = (void*)
      GetProcAddress(m, "cef_v8_value_create_undefined");
  p_cef_v8value_create_int = (void*)GetProcAddress(m, "cef_v8_value_create_int");
  p_cef_v8value_create_double = (void*)GetProcAddress(m, "cef_v8_value_create_double");
  p_cef_v8context_get_current_context = (void*)
      GetProcAddress(m, "cef_v8_context_get_current_context");
  p_cef_shared_message_builder_create = (void*)
      GetProcAddress(m, "cef_shared_process_message_builder_create");
  p_cef_string_userfree_utf16_free = (fp_string_userfree_free_t)(void*)
      GetProcAddress(m, "cef_string_userfree_utf16_free");
  p_cef_process_message_create = (fp_process_message_create_t)(void*)
      GetProcAddress(m, "cef_process_message_create");
  shim_core_load_optional(m);
  if (!p_cef_api_hash || !p_cef_execute_process || !p_cef_initialize || !p_cef_shutdown || !p_cef_id_for_command_id_name ||
      !p_cef_do_message_loop_work || !p_cef_browser_host_create_browser_sync ||
      !p_cef_request_context_create_context ||
      !p_cef_v8value_create_function || !p_cef_v8value_create_string ||
      !p_cef_v8value_create_undefined ||
      !p_cef_v8context_get_current_context ||
      !p_cef_shared_message_builder_create ||
      !p_cef_string_userfree_utf16_free || !p_cef_process_message_create ||
      !p_cef_register_scheme_handler_factory ||
      !p_cef_window_create_top_level || !p_cef_browser_view_create ||
      !p_cef_browser_view_get_for_browser) {
    return -1001;
  }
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

int shim_bootstrap(const unsigned short* cef_release_dir, int dir_len) {
  shim_windows_sandbox_phase("go_cef_bootstrap");
  if (!g_windows_sandbox && !g_windows_standalone_witness) return -1005;
  int rc = load_cef(cef_release_dir, dir_len);
  if (rc != 0) return rc;
  if (!shim_verify_cef_api_hash()) return -1004;
  if (g_windows_sandbox) {
    HMODULE libcef = GetModuleHandleW(L"libcef.dll");
    void (*version_all)(cef_version_info_t*) = libcef ?
        (void*)GetProcAddress(libcef, "cef_version_info_all") : NULL;
    cef_version_info_t version = {0};
    version.size = sizeof(version);
    if (!version_all) return -1006;
    version_all(&version);
    if (memcmp(version.sandbox_compat_hash, CEF_SANDBOX_COMPAT_HASH,
               sizeof(version.sandbox_compat_hash)) != 0) return -1006;
  }

  g_app = (cef_app_t*)shim_rc_new(sizeof(cef_app_t));
  if (g_app == NULL) return -1003;
  g_app->get_browser_process_handler = shim_app_get_browser_process_handler;
  g_app->get_render_process_handler = shim_read_get_render_process_handler;
  g_app->on_register_custom_schemes = shim_home_on_register_custom_schemes;
  g_app->on_before_command_line_processing =
      shim_app_on_before_command_line_processing; /* disable-gpu */

  cef_main_args_t args;
  memset(&args, 0, sizeof(args));
  args.instance = GetModuleHandleW(NULL);
  /* The CEF C API consumes ONE reference from every
   * ref-counted parameter (caller-to-callee transfer). g_app's count starts
   * at 1 (the shim's own permanent reference); without this add_ref,
   * cef_execute_process's release drops it to zero, shim_rc_release frees
   * the block, and the later cef_initialize call in shim_start executes
   * through freed heap -- observed as an execute-access 0xc0000005 at a
   * heap address during launch. The spike never hit this because its
   * refcounts were no-ops. */
  g_app->base.add_ref(&g_app->base);
  shim_child_crash_recorder_install(); /* children only; see its file */
  /* >=0: this process was a CEF subprocess and has finished its work.
   * -1: this is the browser process; continue to shim_start. */
  shim_windows_sandbox_phase("cef_execute_process");
  return p_cef_execute_process(&args, g_app, g_windows_sandbox);
}

int shim_start(const unsigned short* content_dir, int content_len,
               const unsigned short* root_dir, int root_len,
               const unsigned short* shell_dir, int shell_len,
               const unsigned short* log_file, int log_len) {
  cef_settings_t st;
  memset(&st, 0, sizeof(st));
  st.size = sizeof(st);
  if (!g_windows_sandbox && !g_windows_standalone_witness) return -1005;
  /* Only an explicitly enabled standalone engine test can opt out. The
   * packaged entry cannot enter that test path, and fails closed without
   * the bootstrap's sandbox services. */
  st.no_sandbox = g_windows_standalone_witness && !g_windows_sandbox;
  st.log_severity = LOGSEVERITY_WARNING;
  /* No remote debugging endpoint: compositor/AX reads use CEF's private observer. */
  st.remote_debugging_port = 0;
  st.windowless_rendering_enabled = 1; /* web_fetch's offscreen browsers need it at init */
  st.multi_threaded_message_loop = 0; /* single external-pump UI thread */
  st.external_message_pump = 1;       /* paired with on_schedule_message_pump_work */
  /* The global cache path is the persistent content profile. CEF ignores the
   * per-request-context preference flag when its path matches this setting. */
  /* CEF Chrome bootstrap always persists user preferences. */
  shim_set_str(&st.cache_path, content_dir, content_len);
  shim_set_str(&st.root_cache_path, root_dir, root_len);
  shim_set_str(&st.log_file, log_file, log_len);
  shim_branding_settings(&st);

  cef_main_args_t args;
  memset(&args, 0, sizeof(args));
  args.instance = GetModuleHandleW(NULL);
  /* Reference transfer again (see shim_bootstrap): cef_initialize consumes
   * one g_app reference for the browser-process lifetime. */
  g_app->base.add_ref(&g_app->base);
  shim_child_launch_install(shim_browser_process_handler());
  goCefInitializeEntering(shim_lifecycle_epoch);
  if (!p_cef_initialize(&args, &st, g_app, g_windows_sandbox)) return -2;
  shim_lifecycle_initialized();
  shim_branding_started();
  if (!shim_contexts_start(content_dir, content_len, shell_dir, shell_len)) {

    return -4;
  }
  if (!shim_home_register()) {


    return -3;
  }
  return 0;
}

void shim_do_work(void) {
  p_cef_do_message_loop_work();
  shim_lifecycle_poll_windows();
  shim_page_stack_reconcile();
}

int shim_set_bounds(int handle, int x, int y, int w, int h,
                    unsigned int* win32_error) {
  if (win32_error != NULL) *win32_error = 0;
  if (shim_views_is_handle(handle))
    return shim_views_set_bounds(handle, x, y, w, h);
  cef_browser_t* br = shim_table_get(handle);
  if (br == NULL) return 0;
  cef_browser_host_t* host = br->get_host(br);
  if (host == NULL) return 0;
  cef_window_handle_t hwnd = host->get_window_handle(host);
  int applied = 0;
  if (hwnd != NULL && IsWindow((HWND)hwnd)) {
    /* HWND_TOP raises only within the shell's child z-order. It is not
     * HWND_TOPMOST and SWP_NOACTIVATE preserves operator focus. The shell's
     * browser sibling can otherwise remain above this native surface after
     * its own controller resize, leaving content painted but unreachable. */
    SetLastError(0);
    applied = SetWindowPos((HWND)hwnd, HWND_TOP, x, y, w, h, SWP_NOACTIVATE) != 0;
    if (!applied && win32_error != NULL) *win32_error = GetLastError();
    if (applied) shim_owner_refresh(handle);
  }
  host->base.release(&host->base);
  return applied;
}

void shim_show(int handle, int show) {
  if (show && !shim_page_profile_show_allowed(handle)) show = 0;
  /* A secure tab is shown only once the top-level window is excluded from
   * screen capture and read back as excluded; otherwise it stays hidden and
   * Go shows the operator why (shim_secure_capture_windows.c). What Go asked
   * for is kept, so a restore or raise can show it once the gate passes. */
  if (shim_secure_capture_handle(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    if (slot != NULL) slot->capture_wanted_shown = show != 0;
    if (show && !shim_secure_capture_top_level_gate(handle)) show = 0;
  }
  shim_show_native(handle, show);
}

/* Shows or hides handle's content, no gate: the gate's own callers only. */
void shim_show_native(int handle, int show) {
  if (shim_views_is_handle(handle)) {
    shim_views_show(handle, show);
    return;
  }
  cef_browser_t* br = shim_table_get(handle);
  if (br == NULL) return;
  cef_browser_host_t* host = br->get_host(br);
  if (host == NULL) return;
  cef_window_handle_t hwnd = host->get_window_handle(host);
  if (hwnd != NULL) {
    ShowWindow((HWND)hwnd, show ? SW_SHOW : SW_HIDE);
    shim_page_stack_visibility(handle, (HWND)hwnd, show);
    shim_page_stack_reconcile();
  }
  shim_owner_refresh(handle);
  host->base.release(&host->base);
}

unsigned long long shim_get_hwnd(int handle) {
  /* See shim.h. Same acquire/release pattern as
   * shim_set_bounds directly above. */
  cef_browser_t* br = shim_table_get(handle);
  if (br == NULL) return 0;
  cef_browser_host_t* host = br->get_host(br);
  if (host == NULL) return 0;
  cef_window_handle_t hwnd = host->get_window_handle(host);
  host->base.release(&host->base);
  return (unsigned long long)(ULONG_PTR)hwnd; /* ULONG_PTR: from windows.h, no <stdint.h> dependency */
}

/* shim_close lives in shim_content_close_windows.c beside the shell detach. */
