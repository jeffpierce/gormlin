#ifndef CEF_SHIM_NATIVE_PROBE_H
#define CEF_SHIM_NATIVE_PROBE_H

/* Scratch feasibility probe (contracts/ram-native.md, never for merge).
 * Records which native surface a CEF browser owns at a few lifecycle points
 * so a witness can tell an embedded child from a new top-level window.
 *
 * Observe only. The probe takes its own host reference through
 * cef_browser_t::get_host, reads the handle, and releases it. It changes no
 * callback ownership, lifetime or forwarding, and it keeps no pointer past
 * the call.
 *
 * Enabled only on Windows and only when the runner sets GORMLIN_TAB_FIXTURE
 * (the extension-create fixture path), GORMLIN_TAB_TRACE (a wide path) and
 * GORMLIN_TAB_URL (the A page URL). The tag is "A" for the
 * supplied URL, "B" for that URL with its last character changed to 'B', and
 * "-" for anything else, so an untagged default-path window stays visible as
 * a diagnostic rather than passing for evidence. */

#include "shim_internal.h"

#if defined(_WIN32)

static inline int shim_native_probe_env(const WCHAR* name, WCHAR* out, DWORD capacity) {
  DWORD length = GetEnvironmentVariableW(name, out, capacity);
  return length > 0 && length < capacity;
}

static inline const char* shim_native_probe_tag(const cef_string_t* url,
                                                const WCHAR* expected,
                                                int expected_known) {
  if (!expected_known || !url || !url->str || url->length == 0) return "-";
  size_t length = url->length;
  size_t want = 0;
  while (expected[want]) ++want;
  if (want == 0 || length != want) return "-";
  size_t at = 0;
  while (at + 1 < length &&
         (unsigned short)url->str[at] == (unsigned short)expected[at])
    ++at;
  if (at + 1 != length) return "-";
  if ((unsigned short)url->str[at] == (unsigned short)expected[at]) return "A";
  if ((unsigned short)url->str[at] == (unsigned short)L'B') return "B";
  return "-";
}

static inline char* shim_native_probe_text(char* at, char* end, const char* text) {
  if (text) while (*text && at < end) *at++ = *text++;
  return at;
}

static inline char* shim_native_probe_dec(char* at, char* end, unsigned long long value) {
  char digits[24];
  int count = 0;
  do {
    digits[count++] = (char)('0' + (int)(value % 10));
    value /= 10;
  } while (value && count < (int)sizeof digits);
  while (count > 0 && at < end) *at++ = digits[--count];
  return at;
}

/* Line: TAB <event> <cefID> <original> <slot> <HWND> <GA_PARENT> <tag> <direct>.
 * event is a caller literal ("create", "done", "close", "load",
 * "default-create", "default-address", "default-close").
 * original is the lifecycle entry's browser id, or 0 where no entry exists.
 * url is the frame/address URL where the caller has one, else NULL. */
static inline void native_probe(const char* event, cef_browser_t* browser,
                                int original, const cef_string_t* url) {
  WCHAR fixture[1024];
  if (!shim_native_probe_env(L"GORMLIN_TAB_FIXTURE", fixture,
                             (DWORD)(sizeof fixture / sizeof fixture[0])))
    return;
  WCHAR path[1024];
  if (!shim_native_probe_env(L"GORMLIN_TAB_TRACE", path,
                             (DWORD)(sizeof path / sizeof path[0])))
    return;
  WCHAR expected[2048];
  int expected_known = shim_native_probe_env(L"GORMLIN_TAB_URL", expected,
      (DWORD)(sizeof expected / sizeof expected[0]));

  int cef_id = browser ? browser->get_identifier(browser) : 0;
  int slot = cef_id > 0 ? shim_table_find_by_browser_id(cef_id) : 0;
  unsigned long long hwnd = 0;
  unsigned long long parent = 0;
  int direct = 0;
  if (browser) {
    cef_browser_host_t* host = browser->get_host(browser);
    if (host) {
      cef_window_handle_t native = host->get_window_handle(host);
      if (native != 0 && IsWindow((HWND)native)) {
        hwnd = (unsigned long long)(ULONG_PTR)native;
        /* GA_PARENT never returns an owner, unlike GetParent. direct is 1
         * only for a live WS_CHILD window whose GA_PARENT is that parent. */
        HWND owner = GetAncestor((HWND)native, GA_PARENT);
        if (owner != 0 && IsWindow(owner)) {
          parent = (unsigned long long)(ULONG_PTR)owner;
          if ((GetWindowLongPtrW((HWND)native, GWL_STYLE) & WS_CHILD) != 0 &&
              IsChild(owner, (HWND)native))
            direct = 1;
        }
      }
      host->base.release(&host->base);
    }
  }
  const char* tag = shim_native_probe_tag(url, expected, expected_known);

  char kind[32];
  int used = 0;
  if (event) while (event[used] && used < (int)sizeof kind - 1) {
    kind[used] = event[used];
    ++used;
  }
  kind[used] = 0;

  char line[192];
  char* at = line;
  char* end = line + sizeof line;
  at = shim_native_probe_text(at, end, "TAB ");
  at = shim_native_probe_text(at, end, kind);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_dec(at, end, (unsigned long long)(unsigned int)cef_id);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_dec(at, end, (unsigned long long)(unsigned int)original);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_dec(at, end, (unsigned long long)(unsigned int)slot);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_dec(at, end, hwnd);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_dec(at, end, parent);
  at = shim_native_probe_text(at, end, " ");
  at = shim_native_probe_text(at, end, tag);
  at = shim_native_probe_text(at, end, direct ? " 1" : " 0");
  at = shim_native_probe_text(at, end, "\n");

  HANDLE file = CreateFileW(path, FILE_APPEND_DATA,
                            FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                            NULL, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
  if (file == INVALID_HANDLE_VALUE) return;
  DWORD wrote = 0;
  WriteFile(file, line, (DWORD)(at - line), &wrote, NULL);
  CloseHandle(file);
}

#else

static inline void native_probe(const char* event, cef_browser_t* browser,
                                int original, const cef_string_t* url) {
  (void)event;
  (void)browser;
  (void)original;
  (void)url;
}

#endif

#endif /* CEF_SHIM_NATIVE_PROBE_H */
