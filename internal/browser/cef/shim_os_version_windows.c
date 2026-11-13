//go:build windows

#include <windows.h>
#include <string.h>

#include "shim_child_process_windows.h"

/* Chromium reads the Windows version with GetVersionEx. Windows answers that
 * call from the executable's compatibility manifest: an executable that does
 * not declare Windows 10 support is told 6.2 (Windows 8) on any later system.
 * RtlGetVersion always reports the system's real version, so the two side by
 * side show whether the engine is being told the truth. */
typedef LONG(WINAPI* rtl_get_version_fn)(OSVERSIONINFOW*);

int shim_windows_version(int which, unsigned int* major, unsigned int* minor,
                         unsigned int* build) {
  OSVERSIONINFOEXW v;
  int ok = 0;
  memset(&v, 0, sizeof(v));
  v.dwOSVersionInfoSize = sizeof(v);
  if (which == 0) {
    ok = GetVersionExW((OSVERSIONINFOW*)&v) != 0;
  } else {
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    rtl_get_version_fn fn = ntdll == NULL ? NULL
        : (rtl_get_version_fn)(void*)GetProcAddress(ntdll, "RtlGetVersion");
    ok = fn != NULL && fn((OSVERSIONINFOW*)&v) == 0;
  }
  if (!ok) memset(&v, 0, sizeof(v));
  if (major != NULL) *major = (unsigned int)v.dwMajorVersion;
  if (minor != NULL) *minor = (unsigned int)v.dwMinorVersion;
  if (build != NULL) *build = (unsigned int)v.dwBuildNumber;
  return ok;
}
