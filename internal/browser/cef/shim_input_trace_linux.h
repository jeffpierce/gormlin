#ifndef GORMLIN_SHIM_INPUT_TRACE_LINUX_H
#define GORMLIN_SHIM_INPUT_TRACE_LINUX_H

/* Linux half of the input-route receipts (input_trace_linux.go). Chromium
 * reads its own X connection, so Gormlin observes the same input through
 * XInput2 raw events on a second, read-only X connection that the locked
 * main thread polls each turn. kind and role are the input_trace.go contract
 * (kind 1 mouse_down, 2 mouse_up, 3 key_down, 4 key_up, 5 wheel; role 1 shell,
 * 2 page, 4 a Gormlin window whose page was not resolved). */
typedef struct {
  int kind, role, handle;
  unsigned long server_ms; /* X server timestamp of the event */
  unsigned long long native;
} shim_input_trace_event_t;

/* Opens the observer once: 1 ready, -1 unavailable (see the cause). */
int shim_input_trace_linux_open(void);
const char* shim_input_trace_linux_cause(void);
/* Reads queued raw events that address Gormlin; returns how many were written. */
int shim_input_trace_linux_poll(shim_input_trace_event_t* out, int cap);

#endif
