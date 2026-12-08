// Windows CEF bootstrap arguments and admission policy. Kept free of Win32
// headers so the same policy can be tested without loading the browser engine.
#ifndef GORMLIN_WINDOWS_START_POLICY_H
#define GORMLIN_WINDOWS_START_POLICY_H
#include <stddef.h>
#include <stdint.h>
#include <wchar.h>

typedef struct {
  const wchar_t* type;
  size_t type_len;
  const wchar_t* service;
  size_t service_len;
  unsigned int types, services;
  int disable_sandbox, disable_gpu_sandbox;
} shim_windows_role_t;

static inline int shim_windows_arg_space(wchar_t c) {
  return (c >= 9 && c <= 13) || c == 32 || c == 0x85 || c == 0xa0 ||
      c == 0x1680 || (c >= 0x2000 && c <= 0x200a) || c == 0x2028 ||
      c == 0x2029 || c == 0x202f || c == 0x205f || c == 0x3000;
}

static inline int shim_windows_value_is(const wchar_t* v, size_t n, const wchar_t* want) {
  return v && n == wcslen(want) && wmemcmp(v, want, n) == 0;
}

static inline int shim_windows_key_is(const wchar_t* key, size_t size, const wchar_t* want) {
  if (size != wcslen(want)) return 0;
  for (size_t i = 0; i < size; ++i) {
    wchar_t c = key[i];
    if (c >= L'A' && c <= L'Z') c += L'a' - L'A';
    if (c != want[i]) return 0;
  }
  return 1;
}

/* Match the pinned base/command_line.cc's Windows switch parsing: each
 * argument is trimmed, switch names are ASCII case-insensitive, values
 * aren't, "--" ends switches, and single-argument consumes the remainder.
 * Chromium's last value wins; duplicates are never eligible for an exception. */
static inline shim_windows_role_t shim_windows_role(int argc, wchar_t** argv) {
  shim_windows_role_t out = {0};
  for (int i = 1; i < argc; ++i) {
    const wchar_t* start = argv[i];
    const wchar_t* end = start + wcslen(start);
    while (start < end && shim_windows_arg_space(*start)) ++start;
    while (start < end && shim_windows_arg_space(end[-1])) --end;
    if (shim_windows_value_is(start, end - start, L"--")) break;
    if (start == end || (*start != L'-' && *start != L'/')) continue;
    if (*start++ == L'-' && start < end && *start == L'-') ++start;
    const wchar_t* split = start;
    while (split < end && *split != L'=') ++split;
    size_t n = split - start;
    const wchar_t* value = split < end ? split + 1 : end;
    if (shim_windows_key_is(start, n, L"single-argument")) break;
    if (shim_windows_key_is(start, n, L"type")) {
      ++out.types;
      out.type = value;
      out.type_len = end - value;
    } else if (shim_windows_key_is(start, n, L"service-sandbox-type")) {
      ++out.services;
      out.service = value;
      out.service_len = end - value;
    } else if (shim_windows_key_is(start, n, L"no-sandbox")) {
      out.disable_sandbox = 1;
    } else if (shim_windows_key_is(start, n, L"disable-gpu-sandbox")) {
      out.disable_gpu_sandbox = 1;
    }
  }
  return out;
}

/* This only decides policy. The caller obtains target-services and token
 * evidence independently from the vendor bootstrap and the Windows kernel. */
static inline const char* shim_windows_child_refusal(shim_windows_role_t role) {
  if (role.types != 1 || role.services > 1) return "ambiguous_switches";
  if (role.disable_sandbox ||
      (role.disable_gpu_sandbox && shim_windows_value_is(role.type, role.type_len, L"gpu-process")))
    return "sandbox_disabled_by_switch";
  return NULL;
}

static inline int shim_windows_child_exempt(shim_windows_role_t role) {
  return role.types == 1 && role.services == 1 &&
      shim_windows_value_is(role.type, role.type_len, L"utility") &&
      shim_windows_value_is(role.service, role.service_len, L"none");
}

static inline const char* shim_windows_target_refusal(int is_target, int token_known,
                                                        int restricted, int appcontainer,
                                                        uint32_t integrity) {
  if (!is_target) return "target_services_missing";
  if (!token_known) return "token_query_failed";
  if (!appcontainer && (!restricted || integrity > 0x1000))
    return "token_not_confined";
  return NULL;
}
#endif
