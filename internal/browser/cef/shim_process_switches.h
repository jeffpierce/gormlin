#ifndef CEF_SHIM_PROCESS_SWITCHES_H
#define CEF_SHIM_PROCESS_SWITCHES_H

/* The Chromium switches the Windows shim appends to every CEF process
 * (shim_process_switches.c). Exposed so the host can name them in its
 * cef.host.start receipt instead of keeping a second copy of the list. */
int shim_process_switch_count(void);
const char* shim_process_switch_name(int i);

struct _cef_command_line_t;

/* The no-call-home list shared by every OS (shim_callhome_switches.c). */
int shim_callhome_switch_count(void);
int shim_callhome_switch_text(int i, char* out, int cap);
void shim_apply_callhome_switches(struct _cef_command_line_t* command_line);

#endif /* CEF_SHIM_PROCESS_SWITCHES_H */
