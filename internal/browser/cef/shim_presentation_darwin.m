//go:build darwin

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>
#include <math.h>
#include "shim_presentation_mac.h"
#include "shim_views_private.h"

static uint64_t observed_epoch;
uint64_t shim_mac_shell_epoch(void) { return observed_epoch; }

double shim_mac_shell_zoom(void) {
  if (![NSThread isMainThread]) return NAN;
  shim_zoom_state_t state;
  if (shim_zoom_observe(g_shell_handle, &state) != 0) return NAN;
  double factor = pow(1.2, state.level);
  if (!isfinite(factor) || factor <= 0) return NAN;
  observed_epoch = state.epoch;
  return factor;
}

void shim_mac_request_stage_rect(void) {
  static int pending;
  if (![NSThread isMainThread] || pending) return;
  pending = 1;
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 250 * NSEC_PER_MSEC),
      dispatch_get_main_queue(), ^{
    pending = 0;
    cef_browser_t* browser = shim_table_get(g_shell_handle);
    cef_frame_t* frame = browser ? browser->get_main_frame(browser) : NULL;
    if (!frame) return; /* Mount sends current geometry when shell appears. */
    cef_string_t script = {0}, origin = {0};
    double zoom = shim_mac_shell_zoom();
    if (!isfinite(zoom)) { shim_mac_request_stage_rect(); frame->base.release(&frame->base); return; }
    NSString* text = [NSString stringWithFormat:
        @"window.dispatchEvent(new CustomEvent('gormlin:stage-remeasure',{detail:{epoch:'%llu',zoom:%.17g}}))",
        (unsigned long long)observed_epoch, zoom];
    unsigned short units[256];
    [text getCharacters:units range:NSMakeRange(0, [text length])];
    shim_set_str(&script, units, (int)[text length]);
    frame->execute_java_script(frame, &script, &origin, 0);
    frame->base.release(&frame->base);
  });
}
