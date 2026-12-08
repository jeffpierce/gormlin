/* CEF's bootstrap loads this C-only DLL in every process. No Go DLL (and
 * hence no Go DllMain/runtime startup) is loaded in a CEF child. The browser
 * and the app's non-CEF command modes use the content-pinned Go host DLL. */
#include "shim_internal.h"
#include "shim_read_internal.h"
#include "shim_child_process_windows.h"
#include "include/cef_sandbox_win.h"
#include "include/cef_version.h"
#include <bcrypt.h>
#include <shellapi.h>
#include <stddef.h>
#include <stdio.h>
#include <wchar.h>
#include "gormlin_host_hash.h"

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
  if (n == 0 || n >= 1024) return 0;
  while (n > 0 && path[n-1] != L'\\' && path[n-1] != L'/') n--;
  if (n == 0 || n + m >= 1024) return 0;
  memcpy(path + n, suffix, (m + 1) * sizeof(WCHAR));
  return 1;
}

static int has_child_type(void) {
  int argc = 0, found = 0;
  WCHAR** argv = CommandLineToArgvW(GetCommandLineW(), &argc);
  if (!argv) return -1;
  for (int i = 1; i < argc; i++) {
    const WCHAR* arg = argv[i];
    if (wcscmp(arg, L"--") == 0) break;
    if (*arg != L'-' && *arg != L'/') continue;
    ++arg;
    if (argv[i][0] == L'-' && *arg == L'-') ++arg;
    if (_wcsnicmp(arg, L"type", 4) == 0 && (arg[4] == L'=' || arg[4] == 0))
      found = 1;
  }
  LocalFree(argv);
  return found;
}

/* The vendor bootstrap verifies the native client, not a DLL it loads.
 * Pin the final Go DLL bytes in that verified client. Refuse sharing for
 * modification/deletion until the verified image has been mapped. */
static int host_matches(HANDLE file) {
  BCRYPT_ALG_HANDLE algorithm = NULL;
  BCRYPT_HASH_HANDLE hash = NULL;
  unsigned char buffer[16384], digest[32];
  DWORD n;
  int ok = 0;
  if (BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_SHA256_ALGORITHM, NULL, 0) != 0) goto done;
  if (BCryptCreateHash(algorithm, &hash, NULL, 0, NULL, 0, 0) != 0) goto done;
  for (;;) {
    if (!ReadFile(file, buffer, sizeof(buffer), &n, NULL)) goto done;
    if (n == 0) break;
    if (BCryptHashData(hash, buffer, n, 0) != 0) goto done;
  }
  if (BCryptFinishHash(hash, digest, sizeof(digest), 0) != 0) goto done;
  ok = memcmp(digest, k_gormlin_host_sha256, sizeof(digest)) == 0;
done:
  if (hash) BCryptDestroyHash(hash);
  if (algorithm) BCryptCloseAlgorithmProvider(algorithm, 0);
  return ok;
}

static HMODULE load_host(void) {
  WCHAR path[1024];
  HANDLE file;
  HMODULE module = NULL;
  if (!packaged_path(path, L"cef\\gormlin-go.dll")) return NULL;
  file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING,
                     FILE_ATTRIBUTE_NORMAL | FILE_FLAG_SEQUENTIAL_SCAN, NULL);
  if (file == INVALID_HANDLE_VALUE) return NULL;
  if (host_matches(file)) module = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
  CloseHandle(file);
  return module;
}

static int run_cef_child(HINSTANCE instance, void* sandbox_info) {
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
  if (!packaged_path(path, L"cef\\libcef.dll")) return 70;
  module = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
  if (!module) return 70;
  version_all = (void*)GetProcAddress(module, "cef_version_info_all");
  if (!version_all) return 77;
  cef_version.size = sizeof(cef_version);
  version_all(&cef_version);
  if (memcmp(cef_version.sandbox_compat_hash, CEF_SANDBOX_COMPAT_HASH,
             sizeof(cef_version.sandbox_compat_hash)) != 0) return 77;
  hash = (fp_api_hash_t)(void*)GetProcAddress(module, "cef_api_hash");
  actual = hash ? hash(CEF_API_VERSION, 0) : NULL;
  if (actual == NULL || strcmp(actual, CEF_API_HASH_PLATFORM) != 0) return 70;
  execute = (fp_execute_process_t)(void*)GetProcAddress(module, "cef_execute_process");
  if (!execute) return 70;
#define LOAD(pointer, symbol)                                                    \
  do {                                                                            \
    pointer = (void*)GetProcAddress(module, symbol);                               \
    if (!pointer) return 70;                                                      \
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
  if (!app) return 70;
  app->get_render_process_handler = shim_read_get_render_process_handler;
  app->on_register_custom_schemes = shim_home_on_register_custom_schemes;
  app->on_before_command_line_processing = shim_app_on_before_command_line_processing;
  args.instance = instance;
  shim_windows_sandbox_phase("cef_execute_process_native_child");
  rc = execute(&args, app, sandbox_info);
  return rc >= 0 ? rc : 70;
}

CEF_BOOTSTRAP_EXPORT int RunWinMain(HINSTANCE instance, LPWSTR command_line,
                                    int show, void* sandbox_info,
                                    cef_version_info_t* version_info) {
  typedef int (*host_entry)(HINSTANCE, LPWSTR, int, void*, cef_version_info_t*);
  int child = has_child_type();
  HMODULE module;
  host_entry host;
  if (child != 0) {
    shim_windows_record_sandbox_handoff(sandbox_info);
    if (child < 0) return 70;
    if (!sandbox_info || !version_info ||
        version_info->size < offsetof(cef_version_info_t, sandbox_compat_hash) +
                                 sizeof(version_info->sandbox_compat_hash) ||
        memcmp(version_info->sandbox_compat_hash, CEF_SANDBOX_COMPAT_HASH,
               sizeof(version_info->sandbox_compat_hash)) != 0) return 77;
    return run_cef_child(instance, sandbox_info);
  }
  module = load_host();
  host = module ? (host_entry)(void*)GetProcAddress(module, "RunWinMain") : NULL;
  if (!host) {
    fputs("CEF_SANDBOX|host|outcome=refused|cause=host_dll_missing_or_changed\n", stderr);
    return 70;
  }
  return host(instance, command_line, show, sandbox_info, version_info);
}
