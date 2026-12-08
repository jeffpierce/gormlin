//go:build windows && cefbootstrapdll

#include "include/cef_sandbox_win.h"
#include "include/cef_version.h"
#include <stddef.h>
#include <string.h>
#include <wchar.h>
#include "_cgo_export.h"

void shim_windows_record_sandbox_handoff(void* sandbox_info);
int shim_windows_has_cef_child_type(void);
void shim_windows_sandbox_phase(const char* stage);
void shim_set_windows_sandbox(void* sandbox_info);
int shim_bootstrap(const unsigned short* cef_release_dir, int dir_len);

/* Temporary CI control: keep bootstrap, binary, runtime layout, policy, and
 * browser process unchanged. Route only CEF children directly through the
 * same C shim, without waiting for or dispatching through the Go callback.
 * Opt-in controlled by the isolated packaged witness; never relaxes CEF. */
static int native_child_control(void* sandbox_info, int* exit_code) {
  WCHAR enabled[2];
  WCHAR path[1024];
  DWORD length;
  int rc;
  if (GetEnvironmentVariableW(L"GORMLIN_CEF_NATIVE_CHILD_CONTROL", enabled, 2) != 1 ||
      enabled[0] != L'1' || !shim_windows_has_cef_child_type()) return 0;
  *exit_code = 70;
  shim_windows_sandbox_phase("native_control_entered");
  if (sandbox_info == NULL) {
    *exit_code = 77;
    shim_windows_sandbox_phase("native_control_context_missing");
    return 1;
  }
  length = GetModuleFileNameW(NULL, path, 1024);
  if (length == 0 || length >= 1024) return 1;
  while (length > 0 && path[length - 1] != L'\\' && path[length - 1] != L'/')
    length--;
  if (length == 0 || length + 3 > 1000) return 1;
  memcpy(path + length, L"cef", sizeof(L"cef"));
  shim_set_windows_sandbox(sandbox_info);
  rc = shim_bootstrap((const unsigned short*)path, (int)length + 3);
  if (rc >= 0) *exit_code = rc;
  else if (rc == -1005 || rc == -1006) *exit_code = 77;
  if (rc < 0) shim_windows_sandbox_phase("native_control_bootstrap_failed");
  return 1;
}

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
  int control_exit;
  if (native_child_control(sandbox_info, &control_exit)) return control_exit;
  return gormlinRunWindows(sandbox_info);
}
