//go:build windows

#include <windows.h>
#include <shellapi.h>

#include "shim_child_process_windows.h"
#include "shim_windows_start_policy.h"

/* Every CEF child process on Windows (renderer, GPU, utility) is this
 * executable started again with --type=<role>. When Chromium ends a child on
 * purpose (a failed check, an explicit crash, running out of memory) the
 * browser process learns only the exit code, e.g. "GPU process exited
 * unexpectedly: exit_code=-2147483645" (0x80000003) in cef.log, and the place
 * that raised it ends with the process. The recorder writes one line naming
 * that place: the module, the offset inside it, the module's link timestamp
 * and image size (the keys of the engine's published symbols for the pinned
 * CEF build), and whether it was the child's main thread. The line goes to
 * the engine log the child already writes (its --log-file), or to stderr when
 * the child was given none.
 *
 * It only observes. The handler always returns EXCEPTION_CONTINUE_SEARCH, so
 * the process ends exactly as it would without it. It records only codes
 * Chromium raises to end a process and nothing inside a child recovers from;
 * access violations are left out because the renderer's WebAssembly trap
 * handler recovers from them. One record per process: the first such
 * exception is the cause, later ones are its consequences. */

static HANDLE g_log_file = INVALID_HANDLE_VALUE;
static HANDLE g_stderr = INVALID_HANDLE_VALUE;
static DWORD g_main_thread = 0;
static volatile LONG g_recorded = 0;
static char g_type[40] = "unknown";
static char g_service_type[40] = "";
static DWORD g_log_open_error;
static int g_child_detected;
static int g_trace_boot;
static const char* g_log_kind = "not_given";

typedef struct {
  char* p;
  int n;
  int cap;
} line_t;

/* Fixed buffers and no CRT formatting: the handler runs on the faulting
 * thread, possibly with little stack left, and must take no locks. */
static void put(line_t* l, const char* s) {
  while (s != NULL && *s != '\0' && l->n < l->cap - 2) l->p[l->n++] = *s++;
}

static void put_dec(line_t* l, unsigned long long v, int width) {
  char d[24];
  int i = 0;
  do { d[i++] = (char)('0' + v % 10); v /= 10; } while (v != 0 && i < 20);
  while (i < width && i < 20) d[i++] = '0';
  while (i > 0 && l->n < l->cap - 2) l->p[l->n++] = d[--i];
}

static void put_hex(line_t* l, unsigned long long v) {
  static const char k[] = "0123456789abcdef";
  char d[16];
  int i = 0;
  do { d[i++] = k[v & 15]; v >>= 4; } while (v != 0 && i < 16);
  put(l, "0x");
  while (i > 0 && l->n < l->cap - 2) l->p[l->n++] = d[--i];
}

/* Chromium's own log line shape, so the line sorts in with its neighbours. */
static void put_prefix(line_t* l, const char* severity) {
  SYSTEMTIME t;
  GetLocalTime(&t);
  put(l, "[");
  put_dec(l, GetCurrentProcessId(), 0);
  put(l, ":");
  put_dec(l, GetCurrentThreadId(), 0);
  put(l, ":");
  put_dec(l, t.wMonth, 2);
  put_dec(l, t.wDay, 2);
  put(l, "/");
  put_dec(l, t.wHour, 2);
  put_dec(l, t.wMinute, 2);
  put_dec(l, t.wSecond, 2);
  put(l, ".");
  put_dec(l, t.wMilliseconds, 3);
  put(l, ":");
  put(l, severity);
  put(l, ":gormlin_child_crash] process_type=");
  put(l, g_type);
}

static int emit_to(HANDLE out, const line_t* l) {
  DWORD wrote = 0;
  return out != INVALID_HANDLE_VALUE && out != NULL &&
         WriteFile(out, l->p, (DWORD)l->n, &wrote, NULL) && wrote == (DWORD)l->n;
}

static void emit(line_t* l) {
  l->p[l->n++] = '\n';
  if (!emit_to(g_log_file, l) && !emit_to(g_stderr, l)) {
    l->p[l->n] = 0;
    OutputDebugStringA(l->p);
  }
}

static void put_version(line_t* l, const char* label, int which) {
  unsigned int major = 0, minor = 0, build = 0;
  put(l, label);
  if (!shim_windows_version(which, &major, &minor, &build)) {
    put(l, "unknown");
    return;
  }
  put_dec(l, major, 0);
  put(l, ".");
  put_dec(l, minor, 0);
  put(l, ".");
  put_dec(l, build, 0);
}

/* The codes Chromium raises to end a process. 0x80000003 is the breakpoint of
 * its deliberate crash (a failed CHECK, NOTREACHED, an explicit crash; the
 * trap instruction placed after it is never reached first, so it is not
 * listed); 0xE0000008 is its out-of-memory termination; a stack overflow
 * ends the process. */
static const char* recorded_kind(DWORD code) {
  switch (code) {
    case 0x80000003UL: return "breakpoint";
    case 0xC00000FDUL: return "stack_overflow";
    case 0xE0000008UL: return "out_of_memory";
    default: return NULL;
  }
}

static void put_module(line_t* l, void* at) {
  HMODULE mod = NULL;
  WCHAR path[MAX_PATH];
  DWORD n;
  const WCHAR* base;
  char name[64];
  int i = 0;
  if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS |
                              GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                          (LPCWSTR)at, &mod) || mod == NULL) {
    put(l, " module=none address=");
    put_hex(l, (unsigned long long)(ULONG_PTR)at);
    return;
  }
  n = GetModuleFileNameW(mod, path, MAX_PATH);
  if (n >= MAX_PATH) n = MAX_PATH - 1;
  path[n] = 0;
  base = path;
  for (DWORD j = 0; j < n; j++) if (path[j] == L'\\' || path[j] == L'/') base = path + j + 1;
  /* Only the file name, never the folder it was loaded from. */
  for (; base[i] != 0 && i < (int)sizeof(name) - 1; i++)
    name[i] = base[i] < 0x80 ? (char)base[i] : '?';
  name[i] = 0;
  put(l, " module=");
  put(l, i > 0 ? name : "unnamed");
  put(l, " offset=");
  put_hex(l, (unsigned long long)((ULONG_PTR)at - (ULONG_PTR)mod));
  {
    const IMAGE_DOS_HEADER* dos = (const IMAGE_DOS_HEADER*)mod;
    const IMAGE_NT_HEADERS* nt = (const IMAGE_NT_HEADERS*)((const BYTE*)mod + dos->e_lfanew);
    put(l, " module_timestamp=");
    put_hex(l, nt->FileHeader.TimeDateStamp);
    put(l, " module_size=");
    put_hex(l, nt->OptionalHeader.SizeOfImage);
  }
}

static LONG CALLBACK on_exception(EXCEPTION_POINTERS* info) {
  char buf[640];
  line_t l = {buf, 0, (int)sizeof(buf)};
  const char* kind;
  DWORD code;
  if (info == NULL || info->ExceptionRecord == NULL) return EXCEPTION_CONTINUE_SEARCH;
  code = info->ExceptionRecord->ExceptionCode;
  kind = recorded_kind(code);
  if (kind == NULL) return EXCEPTION_CONTINUE_SEARCH;
  if (InterlockedExchange(&g_recorded, 1) != 0) return EXCEPTION_CONTINUE_SEARCH;
  put_prefix(&l, "ERROR");
  put(&l, " exception=");
  put_hex(&l, code);
  put(&l, " kind=");
  put(&l, kind);
  put_module(&l, info->ExceptionRecord->ExceptionAddress);
  put(&l, " thread=");
  put(&l, GetCurrentThreadId() == g_main_thread ? "main" : "other");
  put(&l, " effect=this process ends now and the browser process logs its exit code;"
          " the offset in the symbols of this CEF build names the check that ended it");
  emit(&l);
  return EXCEPTION_CONTINUE_SEARCH;
}

static int has_prefix(const WCHAR* s, const WCHAR* prefix) {
  while (*prefix != 0) if (*s++ != *prefix++) return 0;
  return 1;
}

/* Chromium sends a decimal uint32 log handle, not a filename, when its
 * enable-logging destination is "handle". Borrow that process capability
 * without closing it: Chromium still needs it to initialize logging. Never
 * create a file based on a child command line. */
static HANDLE inherited_log(const WCHAR* s) {
  uint32_t v = 0;
  DWORD flags;
  if (!s || !*s) return INVALID_HANDLE_VALUE;
  for (; *s; ++s) {
    if (*s < L'0' || *s > L'9' || v > (UINT32_MAX - (*s - L'0')) / 10) {
      g_log_open_error = ERROR_INVALID_PARAMETER;
      return INVALID_HANDLE_VALUE;
    }
    v = 10*v + (*s - L'0');
  }
  HANDLE h = (HANDLE)(uintptr_t)v;
  if (!GetHandleInformation(h, &flags)) {
    g_log_open_error = GetLastError();
    return INVALID_HANDLE_VALUE;
  }
  if (!(flags & HANDLE_FLAG_INHERIT) || GetFileType(h) != FILE_TYPE_DISK) {
    g_log_open_error = ERROR_INVALID_HANDLE;
    return INVALID_HANDLE_VALUE;
  }
  return h;
}

static void copy_switch_label(char* out, size_t cap, const WCHAR* value, size_t n) {
  size_t i;
  for (i = 0; value && i < n && i + 1 < cap; ++i) {
    WCHAR c = value[i];
    out[i] = (c >= L'a' && c <= L'z') || (c >= L'0' && c <= L'9') || c == L'-' ? (char)c : '?';
  }
  out[i] = 0;
}

static int open_child_log(void) {
  int argc = 0;
  if (g_child_detected) return 1;
  g_stderr = GetStdHandle(STD_ERROR_HANDLE);
  const WCHAR* raw = GetCommandLineW();
  while (shim_windows_arg_space(*raw)) ++raw;
  LPWSTR* argv = CommandLineToArgvW(raw, &argc);
  if (!argv) return 0;
  shim_windows_role_t role = shim_windows_role(argc, argv);
  if (!role.types) {
    LocalFree(argv);
    return 0;
  }
  copy_switch_label(g_type, sizeof(g_type), role.type, role.type_len);
  copy_switch_label(g_service_type, sizeof(g_service_type), role.service, role.service_len);
  const WCHAR* log = NULL;
  int use_handle = 0;
  for (int i = 1; i < argc; ++i) {
    // Chrome emits these switches canonically. Nothing else is a log capability.
    if (wcscmp(argv[i], L"--") == 0 || has_prefix(argv[i], L"--single-argument")) break;
    if (has_prefix(argv[i], L"--log-file=")) log = argv[i] + 11;
    if (has_prefix(argv[i], L"--enable-logging="))
      use_handle = wcscmp(argv[i] + 17, L"handle") == 0;
  }
  g_main_thread = GetCurrentThreadId();
  WCHAR trace[2];
  g_trace_boot = GetEnvironmentVariableW(L"GORMLIN_CEF_BOOT_WITNESS", trace, 2) == 1 &&
                 trace[0] == L'1';
  if (use_handle && log) g_log_file = inherited_log(log);
  g_log_kind = g_log_file != INVALID_HANDLE_VALUE ? "inherited_handle" :
      use_handle ? "inherited_handle_unavailable" : "not_given";
  g_child_detected = 1;
  LocalFree(argv);
  return 1;
}

static void sandbox_line(const char* record, const char* outcome, const char* stage,
                         const char* cause, DWORD error, DWORD integrity,
                         int restricted, int appcontainer) {
  char buf[512];
  line_t l = {buf, 0, (int)sizeof(buf)};
  put(&l, "CEF_SANDBOX|");
  put(&l, record);
  put(&l, "|outcome=");
  put(&l, outcome);
  put(&l, "|stage=");
  put(&l, stage);
  put(&l, "|cause=");
  put(&l, cause);
  put(&l, "|type=");
  put(&l, g_type);
  put(&l, "|service_sandbox_type=");
  put(&l, g_service_type);
  put(&l, "|pid=");
  put_dec(&l, GetCurrentProcessId(), 0);
  put(&l, "|win32_error=");
  put_dec(&l, error, 0);
  if (outcome && lstrcmpA(outcome, "entered") == 0) {
    put(&l, "|observed=1|integrity=");
    put_dec(&l, integrity, 0);
    put(&l, "|restricted=");
    put_dec(&l, restricted != 0, 0);
    put(&l, "|appcontainer=");
    put_dec(&l, appcontainer != 0, 0);
  } else {
    put(&l, "|observed=0");
  }
  emit(&l);
}

void shim_windows_sandbox_observation(const char* outcome, const char* stage, const char* cause,
    DWORD error, DWORD integrity, int restricted, int appcontainer) {
  open_child_log();
  sandbox_line("helper", outcome, stage, cause, error, integrity, restricted, appcontainer);
}

void shim_windows_sandbox_phase(const char* stage) {
  if (g_trace_boot)
    sandbox_line("trace", "reached", stage, "native_phase_reached", 0, 0, 0, 0);
}

void shim_child_crash_recorder_install(void) {
  if (!open_child_log()) return;
  char buf[512];
  line_t l = {buf, 0, (int)sizeof(buf)};
  int installed;
  /* First in the list, ahead of the Go runtime's handler; it never handles. */
  installed = AddVectoredExceptionHandler(1, on_exception) != NULL;
  put_prefix(&l, installed ? "INFO" : "WARNING");
  put(&l, installed ? " recorder=installed" : " recorder=not_installed");
  put(&l, " log_file=");
  put(&l, g_log_kind);
  if (g_log_open_error != 0) {
    put(&l, " open_error=");
    put_dec(&l, g_log_open_error, 0);
  }
  put_version(&l, " windows_version_seen_by_engine=", 0);
  put_version(&l, " windows_version=", 1);
  if (!installed) put(&l, " effect=a deliberate end of this process will not name the site that raised it");
  emit(&l);
}
