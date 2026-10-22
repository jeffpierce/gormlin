#ifndef GORMLIN_SHIM_FOCUS_TRACE_PRIVATE_H
#define GORMLIN_SHIM_FOCUS_TRACE_PRIVATE_H

void shim_focus_trace_browser(int handle, int phase, int detail);
void shim_focus_trace_shell_native_click(int handle);
void shim_focus_trace_mouse_entry(int handle, int phase);
int shim_focus_trace_native_input_active(void);

#endif
