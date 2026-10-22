//go:build linux

#include "shim.h"

#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#define CHILD_ARG_BYTES (256 * 1024)
#define CHILD_PATH_BYTES 4096
#define CHILD_PATH_UNITS 2001
#define CHILD_TYPE_BYTES 64

extern int shim_utf8_to_utf16(const char*, unsigned short*, int);
extern unsigned int shim_last_error(void);
extern const char* shim_loader_error_detail(void);

static int child_arguments(char* data, size_t cap, int* has_type,
                           char type[CHILD_TYPE_BYTES]) {
  int fd = open("/proc/self/cmdline", O_RDONLY | O_CLOEXEC);
  ssize_t n;
  size_t pos = 0;
  int first = 1;
  *has_type = 0;
  type[0] = 0;
  if (fd < 0) return 0;
  n = read(fd, data, cap);
  close(fd);
  if (n <= 0 || (size_t)n == cap) return 0;
  while (pos < (size_t)n) {
    size_t start = pos, len;
    while (pos < (size_t)n && data[pos] != 0) pos++;
    if (pos == (size_t)n) return 0;
    len = pos - start;
    data[pos++] = 0;
    if (!first) {
      const char* arg = data + start;
      if (strcmp(arg, "--computer-use-worker") == 0 ||
          strcmp(arg, "--internal-browser-capture-worker") == 0 ||
          strcmp(arg, "--gormlin-job-guard") == 0)
        return 0;
      if (len > 7 && memcmp(arg, "--type=", 7) == 0) {
        size_t i, count = len - 7;
        *has_type = 1;
        if (count >= CHILD_TYPE_BYTES) return 2;
        for (i = 0; i < count; i++) {
          unsigned char c = (unsigned char)arg[7 + i];
          if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'))
            return 2;
          type[i] = (char)c;
        }
        type[count] = 0;
      }
    }
    first = 0;
  }
  return *has_type ? 1 : 0;
}

static int selected_cef_dir(char out[CHILD_PATH_BYTES]) {
  const char* override = getenv("GORMLIN_CEF_DIR");
  if (override != NULL && override[0] != 0) {
    size_t n = strlen(override);
    if (n >= CHILD_PATH_BYTES) return 0;
    memcpy(out, override, n + 1);
    return 1;
  }
  char executable[CHILD_PATH_BYTES];
  ssize_t n = readlink("/proc/self/exe", executable, sizeof(executable) - 1);
  if (n <= 0 || (size_t)n >= sizeof(executable) - 1) return 0;
  executable[n] = 0;
  char* slash = strrchr(executable, '/');
  if (slash == NULL) return 0;
  int root = slash == executable;
  if (root) slash[1] = 0;
  else *slash = 0;
  int written = snprintf(out, CHILD_PATH_BYTES, "%s%scef", executable,
                         root ? "" : "/");
  return written > 0 && written < CHILD_PATH_BYTES;
}

static int task_count(void) {
  DIR* tasks = opendir("/proc/self/task");
  struct dirent* entry;
  int count = 0;
  if (tasks == NULL) return -1;
  while ((entry = readdir(tasks)) != NULL) {
    if (entry->d_name[0] == '.') continue;
    if (++count > 4096) { count = -2; break; }
  }
  closedir(tasks);
  return count;
}

static int is_static_tls_failure(int rc) {
  const char* detail = shim_loader_error_detail();
  return rc == -1000 && detail != NULL &&
         strstr(detail, "cannot allocate memory in static TLS block") != NULL;
}

static void report_child(const char* action, const char* type, int threads,
                         const char* result, unsigned int native_error,
                         const char* detail) {
  char safe[320];
  size_t i = 0;
  if (detail != NULL) {
    while (detail[i] != 0 && i + 1 < sizeof(safe)) {
      unsigned char c = (unsigned char)detail[i];
      safe[i] = (c >= 32 && c <= 126 && c != '"' && c != '\\')
                    ? (char)c : '?';
      i++;
    }
  }
  safe[i] = 0;
  fprintf(stderr,
      "gormlin: stage=cef-child-entry action=%s type=%s pid=%ld threads_before=%d result=%s native_error=%u cause=\"%s\"\n",
      action, type, (long)getpid(), threads, result, native_error, safe);
  fflush(stderr);
}

static void run_native_child(void) {
  char args[CHILD_ARG_BYTES], type[CHILD_TYPE_BYTES];
  char dir[CHILD_PATH_BYTES];
  unsigned short wide[CHILD_PATH_UNITS];
  int has_type;
  int found = child_arguments(args, sizeof(args), &has_type, type);
  if (found == 0 || !has_type) return;
  int thread_count = task_count();
  if (found != 1 || type[0] == 0) {
    report_child("rejected", "other", thread_count, "fail:-1004", 0,
                 "invalid or oversized child process type");
    _exit(1);
  }
  if (!selected_cef_dir(dir)) {
    report_child("failed", type, thread_count, "fail:-1002", 0,
                 "selected CEF release directory unavailable or too long");
    _exit(1);
  }
  int units = shim_utf8_to_utf16(dir, wide, CHILD_PATH_UNITS);
  if (units <= 0 || units >= CHILD_PATH_UNITS) {
    report_child("failed", type, thread_count, "fail:-1002", 0,
                 "selected CEF release directory is not valid bounded UTF-8");
    _exit(1);
  }
  report_child("enter", type, thread_count, "started", 0, "");
  int rc = shim_bootstrap(wide, units);
  const char* detail = shim_loader_error_detail();
  char result[24];
  snprintf(result, sizeof(result), "cef:%d", rc);
  report_child("complete", type, thread_count, result, shim_last_error(), detail);
  if (rc >= 0) _exit(rc);
  if (is_static_tls_failure(rc) &&
      getenv("_GORMLIN_CEF_TLS_RETRY") == NULL)
    return;
  _exit(1);
}

__attribute__((constructor)) static void shim_linux_child_entry(void) {
  run_native_child();
}
