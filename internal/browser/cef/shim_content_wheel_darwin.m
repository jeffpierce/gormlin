//go:build darwin

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#include <math.h>
#include <objc/message.h>
#include <stdbool.h>
#include <string.h>
#include "shim_presentation_mac.h"

/* macOS agent wheel (Option A, approved by the project lead 2026-10-21; the one
 * synthesized NSEvent the content input filter allows).
 *
 * CEF's send_mouse_wheel_event on Mac passes a kMouseWheel event to
 * RenderWidgetHostViewMac::RouteOrProcessMouseEvent (the MOUSE overload); on
 * a shown-then-hidden tab that CHECK-crashes in ForwardMouseEventWithLatency-
 * Info (render_widget_host_impl.cc:1631, Chromium 154.0.8037.98). Instead we
 * build ONE unposted, phase-less, pixel-unit scroll NSEvent and call Chromium's
 * own -[RenderWidgetHostViewCocoa scrollWheel:] directly. That method builds a
 * WebMouseWheelEvent and calls RouteOrProcessWheelEvent, the wheel route
 * (render_widget_host_view_cocoa.mm:1784-1811). The event is never posted:
 * no CGEventPost, no tap, no NSApplication sendEvent, and the OS cursor never
 * moves. Phase-less matters: a Began phase installs Chromium's _endWheel-
 * Monitor (which a synthetic Ended never removes) and feeds the HistorySwiper;
 * NSEventPhaseNone with no momentum is the ordinary mouse-wheel path.
 *
 * Every refusal returns a named SHIM_WHEEL_* status with nothing dispatched;
 * there is no fallback route. Main thread only (CEF UI == AppKit main). */

/* THE darwin mechanism switch. Flip to SHIM_WHEEL_MECH_REFUSE and every macOS
 * agent wheel refuses with wheel_disabled_on_platform; nothing is dispatched. */
static const int kMacWheelMechanism = SHIM_WHEEL_MECH_COCOA_SCROLLWHEEL;

enum { kMaxCandidates = 16, kMaxDepth = 32 };

static int fail(shim_wheel_report_t* out, int status, const char* detail) {
  out->status = status;
  out->detail = detail;
  return status;
}

/* Chromium marks a widget view whose RenderWidgetHostViewMac is gone with a
 * dummy host and removes it from its superview on the next runloop turn
 * (render_widget_host_ns_view_bridge.mm:63-72). Its wheel would be a silent
 * no-op, so it is never a candidate. Read-only query, guarded. */
static bool host_disconnected(NSView* view) {
  SEL sel = NSSelectorFromString(@"hostIsDisconnected");
  if (![view respondsToSelector:sel]) return false;
  return ((bool (*)(id, SEL))objc_msgSend)(view, sel);
}

static void collect(NSView* view, Class cls, NSView** found, int* count, int depth) {
  if (depth > kMaxDepth) return;
  for (NSView* child in [view subviews]) {
    if ([child isKindOfClass:cls]) {
      if (*count < kMaxCandidates) found[*count] = child;
      (*count)++;
      continue;
    }
    collect(child, cls, found, count, depth + 1);
  }
}

/* Chromium adds every widget view of the WebContents under the same
 * WebContentsViewCocoa (back-forward cache, prerender, teardown). Exactly one
 * connected view, or exactly one unhidden connected view, is the target.
 * Anything else refuses rather than guessing which document gets the input.
 * Shared with the key path (shim_content_key_darwin.m). */
int shim_mac_widget_view(void* page_view, void** chosen_view, shim_wheel_report_t* out) {
  NSView* page = (NSView*)page_view;
  NSView** chosen = (NSView**)chosen_view;
  Class cls = NSClassFromString(@"RenderWidgetHostViewCocoa");
  if (!cls) return fail(out, SHIM_WHEEL_VIEW_NOT_FOUND, "rwhv_class_missing");
  NSView* found[kMaxCandidates];
  int count = 0;
  if ([page isKindOfClass:cls]) found[count++] = page;
  else collect(page, cls, found, &count, 0);
  out->candidates = count;
  if (count == 0) return fail(out, SHIM_WHEEL_VIEW_NOT_FOUND, "no_rwhv_under_page");
  if (count > kMaxCandidates) return fail(out, SHIM_WHEEL_VIEW_AMBIGUOUS, "too_many_rwhv");
  NSView *connected = nil, *unhidden = nil;
  for (int i = 0; i < count; i++) {
    if (host_disconnected(found[i])) continue;
    out->connected++;
    connected = found[i];
    if (![found[i] isHidden]) { out->unhidden++; unhidden = found[i]; }
  }
  if (out->connected == 0)
    return fail(out, SHIM_WHEEL_VIEW_NOT_FOUND, "all_rwhv_disconnected");
  if (out->connected == 1) *chosen = connected;
  else if (out->unhidden == 1) *chosen = unhidden;
  else return fail(out, SHIM_WHEEL_VIEW_AMBIGUOUS, "multiple_connected_rwhv");
  /* The widget's OWN hidden flag predicts Chromium dropping input (gate 2026-10-21:
     shown-then-hidden had rwhv_unhidden=0 and nothing scrolled; a never-shown tab
     under a hidden ancestor had rwhv_unhidden=1 and scrolled 0->800 with a trusted
     wheel). An ancestor check would refuse the case that works. */
  out->chosen_hidden = [*chosen isHidden] ? 1 : 0;
  if (out->chosen_hidden)
    return fail(out, SHIM_WHEEL_TAB_HIDDEN, "tab_hidden");
  return SHIM_WHEEL_OK;
}

static int check_event(NSEvent* event, NSView* view, NSPoint target, int dx, int dy,
                       shim_wheel_report_t* out) {
  if ([event type] != NSEventTypeScrollWheel) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "event_type");
  if (![event hasPreciseScrollingDeltas]) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "not_precise");
  if ([event phase] != NSEventPhaseNone || [event momentumPhase] != NSEventPhaseNone)
    return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "phased");
  NSEventModifierFlags held = NSEventModifierFlagShift | NSEventModifierFlagControl |
      NSEventModifierFlagOption | NSEventModifierFlagCommand;
  if ([event modifierFlags] & held) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "modifiers");
  /* Chromium reads exactly these CGEvent fields for a continuous wheel
   * (web_input_event_builders_mac.mm WebMouseWheelEventBuilder::Build). */
  CGEventRef back = [event CGEvent];
  if (!back) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "cgevent_readback");
  out->point_delta_x = CGEventGetIntegerValueField(back, kCGScrollWheelEventPointDeltaAxis2);
  out->point_delta_y = CGEventGetIntegerValueField(back, kCGScrollWheelEventPointDeltaAxis1);
  if (!CGEventGetIntegerValueField(back, kCGScrollWheelEventIsContinuous))
    return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "not_continuous");
  if (out->point_delta_x != dx || out->point_delta_y != dy)
    return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "point_delta_mismatch");
  NSWindow* window = [event window];
  out->event_has_window = window != nil;
  NSPoint seen = [event locationInWindow];
  out->event_x = seen.x;
  out->event_y = seen.y;
  if (window && window != [view window])
    return fail(out, SHIM_WHEEL_LOCATION_MISMATCH, "foreign_event_window");
  if (fabs(seen.x - target.x) > 0.01 || fabs(seen.y - target.y) > 0.01)
    return fail(out, SHIM_WHEEL_LOCATION_MISMATCH, "location_in_window");
  return SHIM_WHEEL_OK;
}

static int build_event(NSView* view, int x, int y, int dx, int dy, NSEvent** result,
                       shim_wheel_report_t* out) {
  NSRect frame = [view frame];
  out->view_width = NSWidth(frame);
  out->view_height = NSHeight(frame);
  out->has_window = [view window] != nil;
  /* Exact inverse of Chromium's GetWebEventLocationForEventInView
   * (web_input_event_builders_mac.mm:129-150): local = [view convertPoint:
   * locationInWindow fromView:nil], widget = (local.x, frame.h - local.y).
   * So widget == (x, y) top-left DIP, the same space CEF's mouse x/y used. */
  NSPoint local = NSMakePoint((CGFloat)x, NSHeight(frame) - (CGFloat)y);
  NSPoint target = [view convertPoint:local toView:nil];
  out->window_x = target.x;
  out->window_y = target.y;
  NSArray<NSScreen*>* screens = [NSScreen screens];
  if ([screens count] == 0) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "no_screen");
  CGFloat primary_height = NSHeight([[screens objectAtIndex:0] frame]);
  CGEventRef cg = CGEventCreateScrollWheelEvent2(NULL, kCGScrollEventUnitPixel, 2,
                                                 (int32_t)dy, (int32_t)dx, 0);
  if (!cg) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "cgevent_create");
  /* +[NSEvent eventWithCGEvent:] flips Quartz y by the PRIMARY screen height
   * and applies no window offset; an unposted event has no window. So this
   * Quartz point becomes locationInWindow == target exactly (same algebra as
   * Chromium's cocoa_test_event_utils.mm AttachWindowToCGEvent). check_event
   * verifies the result instead of trusting this. */
  CGEventSetLocation(cg, CGPointMake(target.x, primary_height - target.y));
  CGEventSetFlags(cg, (CGEventFlags)0); /* No human-held modifier rides along. */
  CGEventSetTimestamp(cg, (CGEventTimestamp)([[NSProcessInfo processInfo] systemUptime] * 1e9));
  NSEvent* event = [NSEvent eventWithCGEvent:cg]; /* Retains cg for its life. */
  CFRelease(cg);
  if (!event) return fail(out, SHIM_WHEEL_EVENT_BUILD_FAILED, "nsevent_nil");
  int status = check_event(event, view, target, dx, dy, out);
  if (status == SHIM_WHEEL_OK) *result = event;
  return status;
}

int shim_mac_content_wheel(int handle, int x, int y, int delta_x, int delta_y,
                           shim_wheel_report_t* out) {
  shim_wheel_report_t scratch;
  if (!out) out = &scratch;
  memset(out, 0, sizeof(*out));
  out->mechanism = kMacWheelMechanism;
  out->detail = "none";
  if (kMacWheelMechanism != SHIM_WHEEL_MECH_COCOA_SCROLLWHEEL)
    return fail(out, SHIM_WHEEL_DISABLED, "mechanism_switch_refuse");
  if (![NSThread isMainThread]) return fail(out, SHIM_WHEEL_NOT_MAIN_THREAD, "not_main_thread");
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r) return fail(out, SHIM_WHEEL_NO_CONTENT, "no_content_record");
  if (r->closing) return fail(out, SHIM_WHEEL_NO_CONTENT, "content_closing");
  if (!r->page) return fail(out, SHIM_WHEEL_NO_CONTENT, "no_page_view");
  int status;
  @autoreleasepool {
    NSView* view = nil;
    NSEvent* event = nil;
    status = shim_mac_widget_view(r->page, (void**)&view, out);
    if (status == SHIM_WHEEL_OK)
      status = build_event(view, x, y, delta_x, delta_y, &event, out);
    if (status == SHIM_WHEEL_OK) {
      [view retain]; /* Chromium may detach views while handling input. */
      [view scrollWheel:event];
      [view release];
    }
  }
  return status;
}
