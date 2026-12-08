#ifndef CEF_SHIM_CHILD_PROCESS_WINDOWS_H
#define CEF_SHIM_CHILD_PROCESS_WINDOWS_H

/* Windows only. Observations of the CEF child processes (renderer, GPU,
 * utility), which are this same executable started again with --type=<role>.
 * Kept free of CEF headers so Go files can include it. */

struct _cef_browser_process_handler_t;

/* The Windows version as the browser engine reads it (which = 0: GetVersionEx,
 * whose answer depends on the executable's compatibility manifest) or as the
 * system reports it (which = 1: RtlGetVersion). Returns 1 when filled, 0 when
 * the query failed (the outputs are then 0). */
int shim_windows_version(int which, unsigned int* major, unsigned int* minor,
                         unsigned int* build);

/* Child processes only (the command line carries --type=): records the site
 * of an exception Chromium raises to end the process, in the engine log the
 * child writes to. Call once, before cef_execute_process. Returns at once in
 * the browser process. Implemented in shim_child_crash_windows.c. */
void shim_child_crash_recorder_install(void);

/* Positive receipt records only a bootstrap handoff, never a verified token.
 * The remaining stages are CI-only and contain no URL or document content. */
void shim_windows_record_sandbox_handoff(void* sandbox_info);
void shim_windows_sandbox_phase(const char* stage);

/* Browser process: reports every child process launch (its type and GPU mode
 * switches) to the host. Implemented in shim_child_launch_windows.c. */
void shim_child_launch_install(struct _cef_browser_process_handler_t* bph);

#endif /* CEF_SHIM_CHILD_PROCESS_WINDOWS_H */
