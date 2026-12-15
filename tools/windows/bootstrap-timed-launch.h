/* Whether the Go host would run this launch on a timer. cmd/gormlin/boot_fail.go
 * (interactiveBoot) treats --exit-after-seconds >= 0 as unattended; this mirrors
 * alertEarlyFailureArgs there: "--" ends flags, -name or --name, =value or the
 * next argument, base-0 integer, last valid value wins. No Win32 headers, so it
 * can be checked without loading the browser engine or the Go host. */
#ifndef GORMLIN_BOOTSTRAP_TIMED_LAUNCH_H
#define GORMLIN_BOOTSTRAP_TIMED_LAUNCH_H
#include <stdint.h>
#include <wchar.h>

/* Go's base-0 syntax permits 0b, 0o, 0x and separators. Windows wcstoll
 * would treat some valid timed launches as interactive. Keep the last valid
 * setting when a malformed argument triggers early startup failure. */
static inline int timed_seconds(const wchar_t* value, int previous) {
  int negative = *value == L'-';
  if (negative || *value == L'+') ++value;
  unsigned base = 10;
  int separator_ok = 0;
  if (*value == L'0') {
    switch (value[1]) {
      case L'b': case L'B': base = 2; break;
      case L'o': case L'O': base = 8; break;
      case L'x': case L'X': base = 16; break;
      default: base = 8;
    }
    if (base != 8 || value[1] == L'o' || value[1] == L'O') {
      value += 2;
      separator_ok = 1;
    }
  }
  uint64_t n = 0, limit = (uint64_t)INT64_MAX + negative;
  int digit_seen = 0;
  for (; *value; ++value) {
    wchar_t ch = *value;
    if (ch == L'_' && separator_ok) {
      separator_ok = 0;
      continue;
    }
    unsigned d;
    if (ch >= L'0' && ch <= L'9') d = ch - L'0';
    else if (ch >= L'a' && ch <= L'f') d = ch - L'a' + 10;
    else if (ch >= L'A' && ch <= L'F') d = ch - L'A' + 10;
    else return previous;
    if (d >= base || n > (limit - d) / base) return previous;
    n = n * base + d;
    digit_seen = separator_ok = 1;
  }
  if (!digit_seen || !separator_ok) return previous;
  return !negative || n == 0;
}

static inline int gormlin_timed_launch(int argc, wchar_t** argv) {
  static const wchar_t flag[] = L"exit-after-seconds";
  const size_t n = sizeof(flag) / sizeof(flag[0]) - 1;
  int timed = 0;
  for (int i = 1; i < argc; ++i) {
    const wchar_t* arg = argv[i];
    if (wcscmp(arg, L"--") == 0) break;
    const wchar_t* name = arg[0] != L'-' ? NULL : arg[1] == L'-' ? arg + 2 : arg + 1;
    if (!name) continue;
    /* alertEarlyFailureArgs consumes this value even if it looks like a flag. */
    if (wcscmp(name, L"data-root") == 0) {
      if (i + 1 < argc) ++i;
      continue;
    }
    if (wcsncmp(name, flag, n) != 0 || (name[n] != 0 && name[n] != L'=')) continue;
    const wchar_t* value = name + n + 1;
    if (name[n] == 0) {
      if (i + 1 >= argc) continue;
      value = argv[++i];
    }
    timed = timed_seconds(value, timed);
  }
  return timed;
}
#endif
