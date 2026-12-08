//go:build windows && cefbootstrapdll

#include "include/cef_sandbox_win.h"
#include "include/cef_version.h"
#include <stddef.h>
#include <string.h>
#include "_cgo_export.h"

void shim_windows_record_sandbox_handoff(void* sandbox_info);

CEF_BOOTSTRAP_EXPORT int RunWinMain(HINSTANCE instance, LPWSTR command_line,
                                    int show, void* sandbox_info,
                                    cef_version_info_t* version_info) {
  /* The shim uses GetModuleHandleW(NULL), the same EXE instance. Go's Windows
   * os.Args comes from the original GetCommandLineW, including child switches.
   * The SDK is pinned by the build and the shim checks libcef's API hash. */
  (void)instance;
  (void)command_line;
  (void)show;
  if (!version_info ||
      version_info->size < offsetof(cef_version_info_t, sandbox_compat_hash) +
                               sizeof(version_info->sandbox_compat_hash) ||
      memcmp(version_info->sandbox_compat_hash, CEF_SANDBOX_COMPAT_HASH,
             sizeof(version_info->sandbox_compat_hash)) != 0) {
    /* Pass no capability so ordinary startup emits the typed refusal. */
    sandbox_info = NULL;
  }
  shim_windows_record_sandbox_handoff(sandbox_info);
  return gormlinRunWindows(sandbox_info);
}
