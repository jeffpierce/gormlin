//go:build darwin

#import <AppKit/AppKit.h>
#import <libproc.h>
#import <unistd.h>
#include <stdio.h>
#include "shim_presentation_mac.h"

int shim_mac_ax_window_id(int handle, char* out, size_t cap) {
  if (!out || cap == 0 || ![NSThread isMainThread]) return 0;
  shim_mac_content_t* record = shim_mac_content_get(handle);
  if (!record || record->closing || record->window_id <= 0) return 0;
  pid_t pid = getpid();
  struct proc_bsdinfo info = {0};
  int size = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info));
  if (size != sizeof(info)) return 0;
  unsigned long long start =
      ((unsigned long long)info.pbi_start_tvsec * 1000000ULL) +
      (unsigned long long)info.pbi_start_tvusec;
  int written = snprintf(out, cap, "macwin:%d:%llu:%u", pid, start,
                         (unsigned int)record->window_id);
  return written > 0 && (size_t)written < cap;
}
