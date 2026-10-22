#ifndef CEF_SHIM_PROCESS_SWITCHES_H
#define CEF_SHIM_PROCESS_SWITCHES_H

/* The Chromium switches the Windows shim appends to every CEF process
 * (shim_process_switches.c). Exposed so the host can name them in its
 * cef.host.start receipt instead of keeping a second copy of the list. */
int shim_process_switch_count(void);
const char* shim_process_switch_name(int i);

#endif /* CEF_SHIM_PROCESS_SWITCHES_H */
