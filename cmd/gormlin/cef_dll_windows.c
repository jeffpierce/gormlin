//go:build windows && cefbootstrapdll

#include "include/cef_sandbox_win.h"
#include "include/cef_version.h"
#include <stddef.h>
#include <string.h>
#include "_cgo_export.h"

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
    /* The native dispatcher has already checked this. Never downgrade an
     * incompatible handoff to the "use the bootstrap launcher" error. */
    return 77;
  }
  return gormlinRunWindows(sandbox_info);
}
