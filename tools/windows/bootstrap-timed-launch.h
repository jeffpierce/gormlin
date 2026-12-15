/* Whether the Go host would run this launch on a timer. cmd/gormlin/boot_fail.go
 * (interactiveBoot) treats --exit-after-seconds >= 0 as unattended; this mirrors
 * alertEarlyFailureArgs there: "--" ends flags, -name or --name, =value or the
 * next argument, base-0 integer, last valid value wins. No Win32 headers, so it
 * can be checked without loading the browser engine or the Go host. */
#ifndef GORMLIN_BOOTSTRAP_TIMED_LAUNCH_H
#define GORMLIN_BOOTSTRAP_TIMED_LAUNCH_H
#include <errno.h>
#include <stdlib.h>
#include <wchar.h>

static inline int gormlin_timed_launch(int argc, wchar_t** argv) {
  static const wchar_t flag[] = L"exit-after-seconds";
  const size_t n = sizeof(flag) / sizeof(flag[0]) - 1;
  long long seconds = -1;
  for (int i = 1; i < argc; ++i) {
    const wchar_t* arg = argv[i];
    if (wcscmp(arg, L"--") == 0) break;
    const wchar_t* name = arg[0] != L'-' ? NULL : arg[1] == L'-' ? arg + 2 : arg + 1;
    if (!name || wcsncmp(name, flag, n) != 0 || (name[n] != 0 && name[n] != L'=')) continue;
    const wchar_t* value = name + n + 1;
    if (name[n] == 0) {
      if (i + 1 >= argc) continue;
      value = argv[++i];
    }
    if (!((value[0] >= L'0' && value[0] <= L'9') || value[0] == L'+' || value[0] == L'-')) continue;
    wchar_t* end = NULL;
    errno = 0;
    long long parsed = wcstoll(value, &end, 0);
    if (errno == 0 && end != value && *end == 0) seconds = parsed;
  }
  return seconds >= 0;
}
#endif
