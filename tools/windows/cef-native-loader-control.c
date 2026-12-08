/* Isolated Windows CI control, never part of the release package.
 * The browser and unaffected helper types forward to the original application
 * DLL. A renderer or storage utility uses a native client DLL with no Go
 * DllMain. The vendor bootstrap still supplies the same sandbox services.
 * This measures libcef loading only; it does not provide the app's renderer
 * handlers and cannot stand in for the product/Home witness. */
#include "include/cef_sandbox_win.h"
#include "include/capi/cef_app_capi.h"
#include <shellapi.h>
#include <string.h>
#include <wchar.h>

static int control_child(void) {
  int argc = 0, renderer = 0, utility = 0, storage = 0;
  WCHAR** argv = CommandLineToArgvW(GetCommandLineW(), &argc);
  if (argv == NULL) return 0;
  for (int i = 1; i < argc; i++) {
    if (wcscmp(argv[i], L"--") == 0) break;
    if (wcscmp(argv[i], L"--type=renderer") == 0) renderer = 1;
    else if (wcscmp(argv[i], L"--type=utility") == 0) utility = 1;
    else if (wcscmp(argv[i], L"--utility-sub-type=storage.mojom.StorageService") == 0)
      storage = 1;
  }
  LocalFree(argv);
  return renderer || (utility && storage);
}

static HMODULE load_beside_exe(const WCHAR* relative) {
  WCHAR path[1024];
  DWORD n = GetModuleFileNameW(NULL, path, 1024);
  size_t len = wcslen(relative);
  if (n == 0 || n >= 1024) return NULL;
  while (n > 0 && path[n-1] != L'\\' && path[n-1] != L'/') n--;
  if (n == 0 || n + len >= 1024) return NULL;
  memcpy(path + n, relative, (len + 1) * sizeof(WCHAR));
  return LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
}

CEF_BOOTSTRAP_EXPORT int RunWinMain(HINSTANCE instance, LPWSTR command_line,
                                    int show, void* sandbox_info,
                                    cef_version_info_t* version_info) {
  if (!control_child()) {
    typedef int (*client_main)(HINSTANCE, LPWSTR, int, void*, cef_version_info_t*);
    HMODULE app = load_beside_exe(L"gormlin-go.dll");
    client_main run = app ? (client_main)(void*)GetProcAddress(app, "RunWinMain") : NULL;
    return run ? run(instance, command_line, show, sandbox_info, version_info) : 70;
  }
  if (!sandbox_info) return 77;
  HMODULE cef = load_beside_exe(L"cef\\libcef.dll");
  typedef int (*execute_process)(const cef_main_args_t*, cef_app_t*, void*);
  execute_process exec = cef ? (execute_process)(void*)GetProcAddress(cef, "cef_execute_process") : NULL;
  if (!exec) return 70;
  cef_main_args_t args = {0};
  args.instance = instance;
  int rc = exec(&args, NULL, sandbox_info);
  return rc >= 0 ? rc : 70;
}
