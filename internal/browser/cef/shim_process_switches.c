//go:build windows

#include "shim_internal.h"
#include "shim_process_switches.h"

/* The one list of switches Gormlin appends to every CEF process on Windows.
 * The host logs it in the cef.host.start receipt, so a reader can see which
 * Chromium behaviours are off without opening this file.
 *
 * disable-gpu / disable-gpu-compositing: with hardware acceleration on, the
 * GPU process this executable hosts ends itself with 0x80000003 (Chromium's
 * deliberate crash: a failed check) as soon as the first GPU context is
 * created, three times, and Chromium then turns hardware acceleration off for
 * the session; WebGL has no context after that. The site of that check is not
 * known yet. These two switches keep every process on the software path from
 * the start and stay until it is: shim_child_crash_windows.c writes the site
 * into cef.log, and the host logs every GPU process relaunch
 * (cef.gpu_process.relaunch). Screenshots do not depend on them; the capture
 * path is Windows Graphics Capture of the composed window.
 *
 * disable-stack-profiler: CEF >= 128 runs Chrome's startup stack-sampling
 * profiler, which suspends the browser UI thread and walks it with
 * RtlVirtualUnwind from a ThreadPoolForegroundWorker. Our UI thread is a
 * locked Go thread (external message pump), so a sample taken while Go code
 * runs on a goroutine stack has no Windows unwind data to follow and faults
 * inside ntdll (0xc0000005 at RtlpUnwindPrologue+0x11a on every launch,
 * observed under cdb on 2026-10-22). Chrome's browser-process profiler
 * configuration returns "disabled" when this switch is present.
 *
 * disable-default-apps: Chrome creates no external extension providers (registry
 * Software\Google\Chrome\Extensions, default apps); only Gormlin installs load. */
static const char* const k_process_switches[] = {
    "disable-gpu",
    "disable-gpu-compositing",
    "disable-stack-profiler",
    "disable-default-apps",
};
enum {
  k_process_switch_count =
      (int)(sizeof(k_process_switches) / sizeof(k_process_switches[0]))
};

int shim_process_switch_count(void) { return k_process_switch_count; }

const char* shim_process_switch_name(int i) {
  if (i < 0 || i >= k_process_switch_count) return "";
  return k_process_switches[i];
}

void CEF_CALLBACK shim_app_on_before_command_line_processing(
    cef_app_t* self, const cef_string_t* process_type,
    struct _cef_command_line_t* command_line) {
  (void)self;
  (void)process_type;
  for (int i = 0; i < k_process_switch_count; i++) {
    /* Switch names are short ASCII; widen into a stack buffer. CEF copies
     * the string inside append_switch, so the buffer may die afterwards. */
    unsigned short wide[64];
    int n = 0;
    for (const char* p = k_process_switches[i]; *p != '\0' && n < 63; p++) {
      wide[n++] = (unsigned short)(unsigned char)*p;
    }
    cef_string_t sw;
    shim_set_str(&sw, wide, n);
    command_line->append_switch(command_line, &sw);
  }
  shim_apply_callhome_switches(command_line);
  /* CEF hands this callback its own reference (app cpptoc), as it does
   * on_before_child_process_launch's (gormlin_bugs:591). */
  command_line->base.release(&command_line->base);
}
