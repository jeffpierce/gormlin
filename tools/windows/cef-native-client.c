/* CEF's bootstrap loads this C-only DLL in every process. No Go DLL (and
 * hence no Go DllMain/runtime startup) is loaded in a CEF child. The browser
 * and the app's non-CEF command modes use the content-pinned Go host DLL. */
#include "shim_internal.h"
#include "shim_read_internal.h"
#include "shim_child_process_windows.h"
#include "shim_windows_start_policy.h"
#include "include/cef_sandbox_win.h"
#include "include/cef_version.h"
#include <bcrypt.h>
#include <shellapi.h>
#include <stddef.h>
#include <stdio.h>
#include <wchar.h>
#include "gormlin_host_hash.h"
#include "bootstrap-timed-launch.h"

fp_string_userfree_free_t p_cef_string_userfree_utf16_free;
fp_process_message_create_t p_cef_process_message_create;
cef_v8value_t* (*p_cef_v8value_create_function)(const cef_string_t*, cef_v8handler_t*);
cef_v8value_t* (*p_cef_v8value_create_string)(const cef_string_t*);
cef_v8value_t* (*p_cef_v8value_create_undefined)(void);
cef_v8value_t* (*p_cef_v8value_create_int)(int32_t);
cef_v8value_t* (*p_cef_v8value_create_double)(double);
cef_v8context_t* (*p_cef_v8context_get_current_context)(void);
cef_shared_process_message_builder_t* (*p_cef_shared_message_builder_create)(const cef_string_t*, size_t);

void shim_set_str(cef_string_t* out, const unsigned short* s, int n) {
  memset(out, 0, sizeof(*out));
  if (s != NULL && n > 0) {
    out->str = (void*)s;
    out->length = (size_t)n;
  }
}

/* Native children use the same package path on every launch. Do not let an
 * ambient DLL search path redirect either the engine or privileged Go code. */
static int packaged_path(WCHAR path[1024], const WCHAR* suffix) {
  DWORD n = GetModuleFileNameW(NULL, path, 1024);
  size_t m = wcslen(suffix);
  if (n == 0) return 0;
  if (n >= 1024) { SetLastError(ERROR_INSUFFICIENT_BUFFER); return 0; }
  while (n > 0 && path[n-1] != L'\\' && path[n-1] != L'/') n--;
  if (n == 0 || n + m >= 1024) { SetLastError(ERROR_INSUFFICIENT_BUFFER); return 0; }
  memcpy(path + n, suffix, (m + 1) * sizeof(WCHAR));
  return 1;
}

/* CEF's header deliberately leaves sandbox_info opaque. The pinned
 * Chromium sandbox/win/src/sandbox_types.h defines two pointer-sized
 * raw_ptr slots, broker then target. Read them only after verifying the
 * matching CEF sandbox ABI; never dereference or call either service.
 * Recheck this contract on every CEF pin bump. */
typedef struct { void* broker; void* target; } sandbox_services_t;

static int compatible(cef_version_info_t* v) {
  return v && v->size >= offsetof(cef_version_info_t, sandbox_compat_hash) +
      sizeof(v->sandbox_compat_hash) &&
      memcmp(v->sandbox_compat_hash, CEF_SANDBOX_COMPAT_HASH,
             sizeof(v->sandbox_compat_hash)) == 0;
}

typedef struct {
  DWORD integrity, error;
  BOOL restricted, appcontainer;
} token_state_t;

static int get_token(token_state_t* t) {
  /* The process primary token is the lockdown token; the entry thread can
   * still be impersonating its startup token until CEF lowers it. Win10+
   * process-token pseudo-handle needs no open against the child token DACL. */
#ifdef GetCurrentProcessToken
  HANDLE token = GetCurrentProcessToken();
#else
  HANDLE token = (HANDLE)(LONG_PTR)-4; /* Win32 process-token pseudo-handle. */
#endif
  union { TOKEN_MANDATORY_LABEL label; unsigned char bytes[128]; } label;
  DWORD bytes;
  if (!GetTokenInformation(token, TokenIntegrityLevel, &label, sizeof(label), &bytes) ||
      !GetTokenInformation(token, TokenIsAppContainer, &t->appcontainer,
                           sizeof(t->appcontainer), &bytes)) {
    t->error = GetLastError();
    return 0;
  }
  PSID sid = label.label.Label.Sid;
  if (!IsValidSid(sid) || *GetSidSubAuthorityCount(sid) == 0) {
    t->error = ERROR_INVALID_SID;
    return 0;
  }
  t->integrity = *GetSidSubAuthority(sid, *GetSidSubAuthorityCount(sid) - 1);
  t->restricted = IsTokenRestricted(token);
  return 1;
}

typedef struct { const char* stage; const char* cause; DWORD error; NTSTATUS status; } start_failure_t;

/* The vendor bootstrap verifies the native client, not a DLL it loads.
 * Pin the final Go DLL bytes in that verified client. Refuse sharing for
 * modification/deletion until the verified image has been mapped. */
static int host_matches(HANDLE file, start_failure_t* failure) {
  BCRYPT_ALG_HANDLE algorithm = NULL;
  BCRYPT_HASH_HANDLE hash = NULL;
  unsigned char buffer[16384], digest[32];
  DWORD n;
  int ok = 0;
  failure->stage = "verify_go_host";
  failure->cause = "host_hash_provider_failed";
  if ((failure->status = BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_SHA256_ALGORITHM, NULL, 0)) != 0)
    goto done;
  failure->cause = "host_hash_create_failed";
  if ((failure->status = BCryptCreateHash(algorithm, &hash, NULL, 0, NULL, 0, 0)) != 0) goto done;
  for (;;) {
    if (!ReadFile(file, buffer, sizeof(buffer), &n, NULL)) {
      failure->cause = "host_dll_read_failed";
      failure->error = GetLastError();
      goto done;
    }
    if (n == 0) break;
    failure->cause = "host_hash_update_failed";
    if ((failure->status = BCryptHashData(hash, buffer, n, 0)) != 0) goto done;
  }
  failure->cause = "host_hash_finish_failed";
  if ((failure->status = BCryptFinishHash(hash, digest, sizeof(digest), 0)) != 0) goto done;
  failure->cause = "host_dll_hash_mismatch";
  ok = memcmp(digest, k_gormlin_host_sha256, sizeof(digest)) == 0;
done:
  if (hash) BCryptDestroyHash(hash);
  if (algorithm) BCryptCloseAlgorithmProvider(algorithm, 0);
  if (ok) *failure = (start_failure_t){0};
  return ok;
}

static HMODULE load_host(start_failure_t* failure) {
  WCHAR path[1024];
  if (!packaged_path(path, L"cef\\gormlin-go.dll")) {
    *failure = (start_failure_t){"locate_go_host", "host_dll_path_failed", GetLastError(), 0};
    return NULL;
  }
  HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING,
                            FILE_ATTRIBUTE_NORMAL | FILE_FLAG_SEQUENTIAL_SCAN, NULL);
  if (file == INVALID_HANDLE_VALUE) {
    DWORD e = GetLastError();
    const char* cause = e == ERROR_FILE_NOT_FOUND || e == ERROR_PATH_NOT_FOUND ? "host_dll_missing" :
        e == ERROR_SHARING_VIOLATION ? "host_dll_sharing_failed" : "host_dll_open_failed";
    *failure = (start_failure_t){"open_go_host", cause, e, 0};
    return NULL;
  }
  HMODULE module = NULL;
  if (host_matches(file, failure)) {
    module = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
    if (!module) *failure = (start_failure_t){"load_go_host", "host_dll_load_failed", GetLastError(), 0};
  }
  CloseHandle(file);
  return module;
}

static const char* g_launch = "unknown"; /* timed | interactive, from argv */

/* Last startup failure, independent of the Go data root and stderr. Do not
 * log arguments, document names, paths from argv, or DLL contents. A GUI
 * launch with no error stream still gets a diagnosis and a repair action. */
static void shim_windows_host_refusal(const char* stage, const char* cause, DWORD error, DWORD status) {
  char receipt[512];
  int n = snprintf(receipt, sizeof(receipt), "CEF_SANDBOX|host|outcome=refused|stage=%s|cause=%s"
                   "|launch=%s|win32_error=%lu|ntstatus=0x%08lx|pid=%lu\r\n",
                   stage, cause, g_launch, error, status, GetCurrentProcessId());
  if (n <= 0 || (size_t)n >= sizeof(receipt)) return;
  WCHAR path[1024];
  DWORD len = GetEnvironmentVariableW(L"LOCALAPPDATA", path, sizeof(path)/sizeof(*path));
  DWORD wrote;
  BOOL saved = FALSE;
  if (len > 0 && len + sizeof(L"\\Gormlin\\windows-bootstrap.log")/sizeof(WCHAR) <= sizeof(path)/sizeof(*path)) {
    wcscat(path, L"\\Gormlin");
    CreateDirectoryW(path, NULL);
    wcscat(path, L"\\windows-bootstrap.log");
    HANDLE log = CreateFileW(path, GENERIC_WRITE, FILE_SHARE_READ, NULL, CREATE_ALWAYS,
                             FILE_ATTRIBUTE_NORMAL | FILE_FLAG_OPEN_REPARSE_POINT, NULL);
    if (log != INVALID_HANDLE_VALUE) {
      saved = WriteFile(log, receipt, (DWORD)n, &wrote, NULL) && wrote == (DWORD)n;
      CloseHandle(log);
    }
  }
  HANDLE err = GetStdHandle(STD_ERROR_HANDLE);
  if (err && err != INVALID_HANDLE_VALUE &&
      WriteFile(err, receipt, (DWORD)n, &wrote, NULL) && wrote == (DWORD)n) return;
  OutputDebugStringA(receipt);
  /* --exit-after-seconds: nobody dismisses a modal and the Go timer never
   * started. The receipt file and debug string above are the diagnosis. */
  if (strcmp(g_launch, "timed") == 0) return;
  char message[768];
  snprintf(message, sizeof(message),
           "Gormlin couldn't start safely. Repair or reinstall the current package.\r\n\r\n"
           "Support code: %s (%lu, 0x%08lx).%s", cause, error, status,
           saved ? "\r\nDetails: %LOCALAPPDATA%\\Gormlin\\windows-bootstrap.log" :
                   "\r\nThe startup diagnostic file could not be written.");
  MessageBoxA(NULL, message, "Gormlin startup failed", MB_OK | MB_ICONERROR | MB_SETFOREGROUND);
}

static int refuse_child(int code, const char* stage, const char* cause, DWORD error) {
  shim_windows_sandbox_observation("refused", stage, cause, error, 0, 0, 0);
  return code;
}

static int run_cef_child(HINSTANCE instance, void* sandbox_info, int exempt, token_state_t token) {
  WCHAR path[1024];
  HMODULE module;
  fp_api_hash_t hash;
  fp_execute_process_t execute;
  const char* actual;
  cef_app_t* app;
  cef_version_info_t cef_version = {0};
  void (*version_all)(cef_version_info_t*);
  cef_main_args_t args = {0};
  int rc;
  shim_child_crash_recorder_install();
  if (!packaged_path(path, L"cef\\libcef.dll"))
    return refuse_child(70, "locate_libcef", "libcef_path_failed", GetLastError());
  module = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
  if (!module) return refuse_child(70, "load_libcef", "libcef_load_failed", GetLastError());
  version_all = (void*)GetProcAddress(module, "cef_version_info_all");
  if (!version_all)
    return refuse_child(70, "libcef_exports", "cef_version_info_all_missing", GetLastError());
  cef_version.size = sizeof(cef_version);
  version_all(&cef_version);
  if (!compatible(&cef_version))
    return refuse_child(77, "libcef_sandbox_abi", "libcef_sandbox_abi_mismatch", 0);
  hash = (fp_api_hash_t)(void*)GetProcAddress(module, "cef_api_hash");
  if (!hash) return refuse_child(70, "libcef_exports", "cef_api_hash_missing", GetLastError());
  actual = hash(CEF_API_VERSION, 0);
  if (actual == NULL || strcmp(actual, CEF_API_HASH_PLATFORM) != 0)
    return refuse_child(70, "libcef_api", "libcef_api_hash_mismatch", 0);
  execute = (fp_execute_process_t)(void*)GetProcAddress(module, "cef_execute_process");
  if (!execute) return refuse_child(70, "libcef_exports", "cef_execute_process_missing", GetLastError());
#define LOAD(pointer, symbol)                                                    \
  do {                                                                            \
    pointer = (void*)GetProcAddress(module, symbol);                               \
    if (!pointer) return refuse_child(70, "libcef_exports", symbol "_missing", GetLastError());                                                      \
  } while (0)
  LOAD(p_cef_process_message_create, "cef_process_message_create");
  LOAD(p_cef_string_userfree_utf16_free, "cef_string_userfree_utf16_free");
  LOAD(p_cef_v8value_create_function, "cef_v8_value_create_function");
  LOAD(p_cef_v8value_create_string, "cef_v8_value_create_string");
  LOAD(p_cef_v8value_create_undefined, "cef_v8_value_create_undefined");
  LOAD(p_cef_v8value_create_int, "cef_v8_value_create_int");
  LOAD(p_cef_v8value_create_double, "cef_v8_value_create_double");
  LOAD(p_cef_v8context_get_current_context, "cef_v8_context_get_current_context");
  LOAD(p_cef_shared_message_builder_create, "cef_shared_process_message_builder_create");
#undef LOAD
  app = (cef_app_t*)shim_rc_new(sizeof(*app));
  if (!app) return refuse_child(70, "allocate_app", "app_allocation_failed", ERROR_OUTOFMEMORY);
  app->get_render_process_handler = shim_read_get_render_process_handler;
  app->on_register_custom_schemes = shim_home_on_register_custom_schemes;
  app->on_before_command_line_processing = shim_app_on_before_command_line_processing;
  args.instance = instance;
  shim_windows_sandbox_observation(exempt ? "exempt" : "entered", "before_cef_execute_process",
      exempt ? "utility_policy_none" : "target_and_primary_token_verified", 0,
      token.integrity, token.restricted, token.appcontainer);
  rc = execute(&args, app, sandbox_info);
  return rc >= 0 ? rc : refuse_child(70, "cef_execute_process", "child_not_executed", 0);
}

CEF_BOOTSTRAP_EXPORT int RunWinMain(HINSTANCE instance, LPWSTR command_line,
                                    int show, void* sandbox_info,
                                    cef_version_info_t* version_info) {
  typedef int (*host_entry)(HINSTANCE, LPWSTR, int, void*, cef_version_info_t*);
  int argc = 0;
  const WCHAR* raw = GetCommandLineW();
  while (shim_windows_arg_space(*raw)) ++raw;
  WCHAR** argv = CommandLineToArgvW(raw, &argc);
  if (!argv) {
    DWORD e = GetLastError();
    shim_windows_host_refusal("parse_command_line", "command_line_unavailable", e, 0);
    return 70;
  }
  shim_windows_role_t role = shim_windows_role(argc, argv);
  g_launch = gormlin_timed_launch(argc, argv) ? "timed" : "interactive";
  if (role.types) {
    const char* cause = shim_windows_child_refusal(role);
    int exempt = shim_windows_child_exempt(role);
    token_state_t token = {0};
    LocalFree(argv);
    if (cause) return refuse_child(77, "sandbox_policy", cause, 0);
    if (!compatible(version_info))
      return refuse_child(77, "bootstrap_abi", "bootstrap_sandbox_abi_mismatch", 0);
    if (!sandbox_info) return refuse_child(77, "bootstrap_context", "bootstrap_context_missing", 0);
    sandbox_services_t services;
    memcpy(&services, sandbox_info, sizeof(services));
    if (!exempt) {
      int target = services.target != NULL && services.broker == NULL;
      int known = target && get_token(&token);
      cause = shim_windows_target_refusal(target, known, token.restricted,
                                          token.appcontainer, token.integrity);
      if (cause) return refuse_child(77, "sandbox_target", cause, token.error);
    } else if (services.broker || services.target) {
      return refuse_child(77, "sandbox_policy", "utility_none_services_unexpected", 0);
    }
    return run_cef_child(instance, sandbox_info, exempt, token);
  }
  LocalFree(argv);
  if (role.disable_sandbox || role.disable_gpu_sandbox) {
    shim_windows_host_refusal("sandbox_policy", "sandbox_disabled_by_switch", 0, 0);
    return 77;
  }
  if (!compatible(version_info)) {
    shim_windows_host_refusal("bootstrap_abi", "bootstrap_sandbox_abi_mismatch", 0, 0);
    return 77;
  }
  sandbox_services_t services = {0};
  if (sandbox_info) memcpy(&services, sandbox_info, sizeof(services));
  if (!services.broker || services.target) {
    shim_windows_host_refusal("bootstrap_context", "broker_services_missing", 0, 0);
    return 77;
  }
  start_failure_t failure = {0};
  HMODULE module = load_host(&failure);
  host_entry host = module ? (host_entry)(void*)GetProcAddress(module, "RunWinMain") : NULL;
  if (module && !host)
    failure = (start_failure_t){"go_host_exports", "host_entry_missing", GetLastError(), 0};
  if (!host) {
    shim_windows_host_refusal(failure.stage, failure.cause, failure.error, (DWORD)failure.status);
    return 70;
  }
  return host(instance, command_line, show, sandbox_info, version_info);
}
