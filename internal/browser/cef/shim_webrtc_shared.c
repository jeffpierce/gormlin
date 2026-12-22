//go:build windows || darwin || linux

/* The memory behind the WebRTC rule (shim_webrtc.h). The browser process makes
 * it before the first CEF child starts. A child maps it before its sandbox
 * closes, so every renderer has the rule from its first instruction. */
#include "shim_internal.h"
#include "shim_webrtc.h"
#include <stdio.h>
#if defined(_WIN32)
#include <sddl.h>
#else
#include <fcntl.h>
#include <sys/mman.h>
#endif

shim_rtc_rules_t* shim_rtc_rules; /* read only in a child */
shim_rtc_docs_t* shim_rtc_docs;
#define NAME_CAP 64
static char base_name[NAME_CAP];

#if defined(_WIN32)

/* A renderer's token may read this user's section as it starts, and may write
 * to one labelled for its integrity level. */
static SECURITY_ATTRIBUTES* section_security(int writable, SECURITY_ATTRIBUTES* sa) {
  HANDLE token = NULL;
  union { TOKEN_USER user; unsigned char bytes[256]; } info;
  DWORD n;
  WCHAR *sid = NULL, sddl[256];
  int ok = OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &token) &&
           GetTokenInformation(token, TokenUser, &info, sizeof(info), &n) &&
           ConvertSidToStringSidW(info.user.User.Sid, &sid);
  if (token != NULL) CloseHandle(token);
  if (!ok) return NULL;
  _snwprintf_s(sddl, 256, _TRUNCATE, L"D:(A;;GA;;;%ls)%ls", sid, writable ? L"S:(ML;;NW;;;S-1-16-0)" : L"");
  LocalFree(sid);
  memset(sa, 0, sizeof(*sa));
  sa->nLength = sizeof(*sa);
  return ConvertStringSecurityDescriptorToSecurityDescriptorW(
      sddl, SDDL_REVISION_1, &sa->lpSecurityDescriptor, NULL) ? sa : NULL;
}

static void* map(const char* suffix, size_t size, int create, int writable) {
  WCHAR name[NAME_CAP + 16];
  SECURITY_ATTRIBUTES sa;
  HANDLE section;
  void* view = NULL;
  _snwprintf_s(name, NAME_CAP + 16, _TRUNCATE, L"Local\\%hs%hs", base_name, suffix);
  if (create) {
    if (section_security(writable, &sa) == NULL) return NULL;
    section = CreateFileMappingW(INVALID_HANDLE_VALUE, &sa, PAGE_READWRITE, 0, (DWORD)size, name);
    if (section != NULL && GetLastError() == ERROR_ALREADY_EXISTS) { CloseHandle(section); section = NULL; }
    LocalFree(sa.lpSecurityDescriptor);
  } else {
    section = OpenFileMappingW(writable ? FILE_MAP_WRITE : FILE_MAP_READ, FALSE, name);
  }
  if (section != NULL)
    view = MapViewOfFile(section, create || writable ? FILE_MAP_WRITE : FILE_MAP_READ, 0, 0, size);
  /* The browser keeps its handle: the name lives as long as one is open. */
  if (section != NULL && !create) CloseHandle(section);
  return view;
}

#else

static void* map(const char* suffix, size_t size, int create, int writable) {
  char name[NAME_CAP + 16];
  void* view;
  snprintf(name, sizeof(name), "/%s%s", base_name, suffix);
  if (create) shm_unlink(name);
  int fd = shm_open(name, create ? O_RDWR | O_CREAT | O_EXCL : writable ? O_RDWR : O_RDONLY, 0600);
  if (fd < 0) return NULL;
  if (create && ftruncate(fd, (off_t)size) != 0) { close(fd); shm_unlink(name); return NULL; }
  view = mmap(NULL, size, create || writable ? PROT_READ | PROT_WRITE : PROT_READ, MAP_SHARED, fd, 0);
  close(fd);
  return view == MAP_FAILED ? NULL : view;
}

#endif

static int map_both(int create) {
  shim_rtc_rules = (shim_rtc_rules_t*)map("r", sizeof(*shim_rtc_rules), create, 0);
  shim_rtc_docs = (shim_rtc_docs_t*)map("d", sizeof(*shim_rtc_docs), create, 1);
  return shim_rtc_rules != NULL && shim_rtc_docs != NULL;
}

/* Browser process, before cef_initialize. Without the memory no browser can be
 * ruled, and Go refuses to let an agent with site rules drive one. */
void shim_rtc_shared_create(void) {
#if defined(_WIN32)
  unsigned long process = GetCurrentProcessId();
#else
  unsigned long process = (unsigned long)getpid();
#endif
  if (shim_rtc_rules != NULL) return;
  snprintf(base_name, sizeof(base_name), "gormlin%lx", process); /* macOS allows 31 characters */
  if (!map_both(1)) shim_rtc_rules = NULL;
#if defined(__linux__)
  /* Renderers are forked from the zygote, which inherits this. */
  setenv(SHIM_RTC_SWITCH, base_name, 1);
#endif
}

void shim_rtc_shared_remove(void) {
#if !defined(_WIN32)
  char name[NAME_CAP + 16];
  if (base_name[0] == 0) return;
  for (int i = 0; i < 2; i++) {
    snprintf(name, sizeof(name), "/%s%s", base_name, i ? "d" : "r");
    shm_unlink(name);
  }
#endif
}

int shim_rtc_shared_open(const char* base) {
  if (base == NULL || base[0] == 0 || strlen(base) >= sizeof(base_name)) return 0;
  strcpy(base_name, base);
  return map_both(0);
}

#if defined(_WIN32)
int shim_rtc_shared_open_from_command_line(void) {
  static const WCHAR name[] = L"--" SHIM_RTC_SWITCH_W L"=";
  const WCHAR* at = wcsstr(GetCommandLineW(), name);
  char base[NAME_CAP];
  int n = 0;
  if (at == NULL) return 0;
  for (at += wcslen(name); n < NAME_CAP - 1 && ((*at >= L'0' && *at <= L'9') || (*at >= L'a' && *at <= L'z')); at++)
    base[n++] = (char)*at;
  base[n] = 0;
  return shim_rtc_shared_open(base);
}
#endif

#ifndef GORMLIN_CEF_NATIVE_CHILD
/* CEF is about to start a child. The command line is borrowed. */
void shim_rtc_shared_launch(cef_command_line_t* line) {
  unsigned short name[32], value[NAME_CAP];
  cef_string_t n, v;
  int i = 0, j = 0;
  if (shim_rtc_rules == NULL) return;
  for (const char* p = SHIM_RTC_SWITCH; *p; p++) name[i++] = (unsigned char)*p;
  for (const char* p = base_name; *p; p++) value[j++] = (unsigned char)*p;
  shim_set_str(&n, name, i);
  shim_set_str(&v, value, j);
  line->append_switch_with_value(line, &n, &v);
}
#endif
