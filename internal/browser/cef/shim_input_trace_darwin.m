//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_internal.h"
#include "shim_mac_page_window.h"

/* Input-route receipts (input_trace_darwin.go, input_trace.go): classifies
 * one NSEvent shim_mac_pump_events just dequeued and names the window it is
 * addressed to. Read-only: the event is never edited or consumed. Main
 * thread only. Kinds and roles are the input_trace.go contract. */
extern unsigned long long goCefInputDequeued(int kind, long long os_queue_us,
                                             int role, int handle,
                                             unsigned long long native);

typedef struct { void* window; int handle; } trace_page_match_t;

static void match_page(shim_mac_page_window_t* pw, void* arg) {
  trace_page_match_t* match = (trace_page_match_t*)arg;
  if (match->handle == 0 && pw->ns_window != NULL && pw->ns_window == match->window)
    match->handle = pw->handle;
}

static int event_kind(NSEventType type) {
  switch (type) {
    case NSEventTypeLeftMouseDown:
    case NSEventTypeRightMouseDown:
    case NSEventTypeOtherMouseDown: return 1;
    case NSEventTypeLeftMouseUp:
    case NSEventTypeRightMouseUp:
    case NSEventTypeOtherMouseUp: return 2;
    case NSEventTypeKeyDown: return 3;
    case NSEventTypeKeyUp: return 4;
    case NSEventTypeScrollWheel: return 5;
    default: return 0;
  }
}

unsigned long long shim_input_trace_dequeue(NSEvent* event) {
  int kind = event_kind([event type]);
  if (kind == 0) return 0;
  /* Event timestamps and systemUptime share the since-boot clock. A
   * synthesized event may carry no timestamp: its queue time is unmeasured. */
  NSTimeInterval stamp = [event timestamp];
  NSTimeInterval age = [[NSProcessInfo processInfo] systemUptime] - stamp;
  long long os_queue_us = (stamp > 0 && age >= 0 && age < 3600) ? (long long)(age * 1e6) : -1;
  NSWindow* window = [event window];
  int role = 0, handle = 0;
  if (window != nil) {
    trace_page_match_t match = { (__bridge void*)window, 0 };
    shim_mac_page_registry_each(match_page, &match);
    NSView* shell = (g_window && g_window->get_window_handle)
        ? (NSView*)g_window->get_window_handle(g_window) : nil;
    if (match.handle != 0) {
      role = 2;
      handle = match.handle;
    } else if (shell != nil && [shell window] == window) {
      role = 1;
      handle = g_shell_handle > 0 ? g_shell_handle : 0;
    } else {
      role = 3;
    }
  }
  return goCefInputDequeued(kind, os_queue_us, role, handle,
      window != nil ? (unsigned long long)[window windowNumber] : 0);
}
