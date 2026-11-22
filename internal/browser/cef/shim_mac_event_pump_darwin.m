//go:build darwin

#import <AppKit/AppKit.h>
#import <CoreFoundation/CoreFoundation.h>
#include "shim_internal.h"
#include "shim_mac_key_route.h"

/* The AppKit half of the Go-owned main loop (mainthread_darwin.go), and the
 * service that keeps CEF work and host commands running while AppKit holds
 * the thread inside [NSApp sendEvent:].
 *
 * A window edge drag, a title-bar drag or menu-bar tracking turns one
 * sendEvent: into AppKit's own tracking loop, which runs the run loop in
 * NSEventTrackingRunLoopMode until the mouse goes up. The Go loop cannot run
 * until it returns, so the page and the shell stopped repainting until
 * mouse-up. As in cefclient's external pump for macOS, a timer in the common
 * modes fires inside that loop; it calls Go (goCefMacTrackingPump) only while
 * a sendEvent: issued here is still running, never re-entrantly, and never
 * from a run loop that CEF work itself opened. */
extern void goCefMacTrackingPump(void);
/* Input-route receipts (shim_input_trace_darwin.m, input_trace.go). */
unsigned long long shim_input_trace_dequeue(NSEvent* event);
extern void goCefInputHanded(unsigned long long id);

static CFRunLoopTimerRef g_tracking_timer;
static int g_send_depth;        /* sendEvent: calls from shim_mac_pump_events in flight */
static int g_tracking_in_go;    /* goCefMacTrackingPump is running */
static unsigned long long g_tracking_fires;

static void tracking_fire(CFRunLoopTimerRef timer, void* info) {
  (void)timer; (void)info;
  if (g_send_depth == 0 || g_tracking_in_go) return;
  g_tracking_in_go = 1;
  ++g_tracking_fires;
  goCefMacTrackingPump();
  g_tracking_in_go = 0;
}

/* Installed once with the CEF host; returns 1 when the timer is scheduled. */
int shim_mac_tracking_pump_install(void) {
  if (![NSThread isMainThread]) return 0;
  if (g_tracking_timer) return 1;
  const CFTimeInterval interval = 0.004; /* the Go loop's fallback cadence */
  g_tracking_timer = CFRunLoopTimerCreate(kCFAllocatorDefault,
      CFAbsoluteTimeGetCurrent() + interval, interval, 0, 0, tracking_fire, NULL);
  if (!g_tracking_timer) return 0;
  CFRunLoopAddTimer(CFRunLoopGetMain(), g_tracking_timer, kCFRunLoopCommonModes);
  return 1;
}

/* Timer fires that reached Go since boot (the Go side counts per loop). */
unsigned long long shim_mac_tracking_fires(void) { return g_tracking_fires; }

void shim_mac_pump_events(void) {
  @autoreleasepool {
    /* CEF's external pump invokes CefDoMessageLoopWork separately. Keep Cocoa
     * responsive, including window input and tracking-mode callbacks. */
    CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.001, true);
    for (int i = 0; i < 32; ++i) {
      NSEvent* event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                        untilDate:[NSDate dateWithTimeIntervalSinceNow:0]
                                           inMode:NSDefaultRunLoopMode
                                          dequeue:YES];
      if (event == nil) break;
      /* Command key-downs have been seen to vanish before sendEvent: while
       * CEF content has focus. Report every key-down this pump dequeues and
       * act on Command-Q here, at the source, before dispatch. */
      if ([event type] == NSEventTypeKeyDown) {
        BOOL quit = shim_mac_key_is_quit(event);
        shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_PUMP_DEQUEUE, quit ? 1 : 0);
        if (quit) {
          shim_mac_request_application_quit();
          continue;
        }
      }
      unsigned long long trace = shim_input_trace_dequeue(event);
      ++g_send_depth;
      [NSApp sendEvent:event];
      --g_send_depth;
      if (trace != 0) goCefInputHanded(trace);
    }
    [NSApp updateWindows];
  }
}
