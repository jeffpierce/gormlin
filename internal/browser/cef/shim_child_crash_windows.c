//go:build windows

#include <windows.h>
#include <shellapi.h>

#include "shim_child_process_windows.h"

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

static int all_digits(const WCHAR* s) {
  if (s == NULL || *s == 0) return 0;
  for (; *s != 0; s++) if (*s < L'0' || *s > L'9') return 0;
  return 1;
}

static void emit(line_t* l) {
  DWORD wrote = 0;
  HANDLE out = g_log_file != INVALID_HANDLE_VALUE ? g_log_file : g_stderr;
  l->p[l->n++] = '\n';
  if (out != INVALID_HANDLE_VALUE && out != NULL) WriteFile(out, l->p, (DWORD)l->n, &wrote, NULL);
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

static int open_child_log(void) {
  int argc = 0, i;
  if (g_child_detected) return 1;
  LPWSTR* argv = CommandLineToArgvW(GetCommandLineW(), &argc);
  const WCHAR* type = NULL;
  const WCHAR* log_path = NULL;
  const WCHAR* service_type = NULL;
  if (argv == NULL) return 0; /* no argument list: not a child CEF started */
  for (i = 1; i < argc; i++) {
    if (has_prefix(argv[i], L"--type=")) type = argv[i] + 7;
    else if (has_prefix(argv[i], L"--log-file=")) log_path = argv[i] + 11;
    else if (has_prefix(argv[i], L"--service-sandbox-type=")) service_type = argv[i] + 23;
  }
  /* No --type: the browser process, whose own crashes reach the Go runtime's
   * trace or Windows error reporting. */
  if (type == NULL) {
    LocalFree(argv);
    return 0;
  }
  for (i = 0; type[i] != 0 && i < (int)sizeof(g_type) - 1; i++)
    g_type[i] = type[i] < 0x80 ? (char)type[i] : '?';
  g_type[i] = 0;
  if (service_type != NULL) {
    for (i = 0; service_type[i] != 0 && i < (int)sizeof(g_service_type) - 1; i++)
      g_service_type[i] = service_type[i] < 0x80 ? (char)service_type[i] : '?';
    g_service_type[i] = 0;
  }
  g_main_thread = GetCurrentThreadId();
  WCHAR trace[2];
  g_trace_boot = GetEnvironmentVariableW(L"GORMLIN_CEF_BOOT_WITNESS", trace, 2) == 1 &&
                 trace[0] == L'1';
  g_stderr = GetStdHandle(STD_ERROR_HANDLE);
  /* The engine gives a child its log as an inherited handle number, not a
   * path. A number is never opened as a file: that would create a file of
   * that name in whatever folder the application was started from. */
  if (log_path != NULL && log_path[0] != 0 && !all_digits(log_path)) {
    g_log_file = CreateFileW(log_path, FILE_APPEND_DATA,
                             FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                             NULL, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    if (g_log_file == INVALID_HANDLE_VALUE) g_log_open_error = GetLastError();
  }
  g_log_kind = g_log_file != INVALID_HANDLE_VALUE ? "open" : log_path == NULL ? "not_given"
          : all_digits(log_path) ? "handle_number_not_opened" : "open_failed";
  g_child_detected = 1;
  LocalFree(argv);
  return 1;
}

static void sandbox_line(const char* record, const char* stage, const char* cause) {
  char buf[512];
  line_t l = {buf, 0, (int)sizeof(buf)};
  put(&l, "CEF_SANDBOX|");
  put(&l, record);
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
  emit(&l);
}

/* Runs on the native entry thread before crossing into Go. The borrowed
 * structure is configuration, not proof that the kernel token is restricted. */
void shim_windows_record_sandbox_handoff(void* sandbox_info) {
  if (open_child_log())
    sandbox_line("helper|outcome=handoff", "RunWinMain",
                 sandbox_info ? "bootstrap_context_supplied" : "bootstrap_context_missing");
}

int shim_windows_has_cef_child_type(void) { return g_child_detected; }

void shim_windows_sandbox_phase(const char* stage) {
  if (g_trace_boot)
    sandbox_line("trace", stage, "native_phase_reached");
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
