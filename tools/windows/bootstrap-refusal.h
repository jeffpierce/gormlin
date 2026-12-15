#ifndef GORMLIN_BOOTSTRAP_REFUSAL_H
#define GORMLIN_BOOTSTRAP_REFUSAL_H

/* Last startup failure, independent of the Go data root and stderr. Do not
 * log arguments, document names, paths from argv, or DLL contents. A GUI
 * launch with no error stream still gets a diagnosis and a repair action. */
static void shim_windows_host_refusal(const char* launch, const char* stage, const char* cause, DWORD error, DWORD status) {
  char receipt[512];
  int n = snprintf(receipt, sizeof(receipt), "CEF_SANDBOX|host|outcome=refused|stage=%s|cause=%s"
                   "|launch=%s|win32_error=%lu|ntstatus=0x%08lx|pid=%lu\r\n",
                   stage, cause, launch, error, status, GetCurrentProcessId());
  if (n <= 0 || (size_t)n >= sizeof(receipt)) return;
  WCHAR path[1024];
  DWORD len = GetEnvironmentVariableW(L"LOCALAPPDATA", path, sizeof(path)/sizeof(*path));
  DWORD wrote;
  BOOL saved = FALSE;
  if (len > 0 && len + sizeof(L"\\Gormlin\\windows-bootstrap.log")/sizeof(WCHAR) <= sizeof(path)/sizeof(*path)) {
    wcscat(path, L"\\Gormlin");
    CreateDirectoryW(path, NULL);
    wcscat(path, L"\\windows-bootstrap.log");
    HANDLE log = CreateFileW(path, GENERIC_WRITE, FILE_SHARE_READ, NULL, CREATE_ALWAYS,
                             FILE_ATTRIBUTE_NORMAL | FILE_FLAG_OPEN_REPARSE_POINT, NULL);
    if (log != INVALID_HANDLE_VALUE) {
      saved = WriteFile(log, receipt, (DWORD)n, &wrote, NULL) && wrote == (DWORD)n;
      CloseHandle(log);
    }
  }
  HANDLE err = GetStdHandle(STD_ERROR_HANDLE);
  if (err && err != INVALID_HANDLE_VALUE &&
      WriteFile(err, receipt, (DWORD)n, &wrote, NULL) && wrote == (DWORD)n) return;
  OutputDebugStringA(receipt);
  /* Before Go starts, an unreadable command line can also be a timed run.
   * Only a known interactive launch can wait for someone to dismiss a modal. */
  if (strcmp(launch, "interactive") != 0) return;
  char message[768];
  snprintf(message, sizeof(message),
           "Gormlin couldn't start safely. Repair or reinstall the current package.\r\n\r\n"
           "Support code: %s (%lu, 0x%08lx).%s", cause, error, status,
           saved ? "\r\nDetails: %LOCALAPPDATA%\\Gormlin\\windows-bootstrap.log" :
                   "\r\nThe startup diagnostic file could not be written.");
  MessageBoxA(NULL, message, "Gormlin startup failed", MB_OK | MB_ICONERROR | MB_SETFOREGROUND);
}

#endif
