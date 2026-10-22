//go:build darwin

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include <math.h>
#include "shim_presentation_mac.h"

@interface GormlinAgentCursorView : NSView {
  int handle_;
  uint64_t incarnation_;
  int browser_id_;
}
- (id)initWithRecord:(shim_mac_content_t*)record;
- (shim_mac_content_t*)liveRecord;
@end

static int cursor_record(shim_mac_content_t* r);

@implementation GormlinAgentCursorView
- (id)initWithRecord:(shim_mac_content_t*)r {
  if ((self = [super initWithFrame:NSZeroRect])) {
    handle_ = r->handle; incarnation_ = r->incarnation; browser_id_ = r->browser_id;
    self.wantsLayer = YES;
    self.accessibilityElement = NO;
    self.hidden = YES;
  }
  return self;
}
- (BOOL)isFlipped { return YES; }
- (BOOL)isOpaque { return NO; }
- (NSView*)hitTest:(NSPoint)point { (void)point; return nil; }
- (shim_mac_content_t*)liveRecord {
  shim_mac_content_t* r = shim_mac_content_get(handle_);
  if (!r || r->incarnation != incarnation_ || r->browser_id != browser_id_ ||
      r->cursor != self || r->closing) return NULL;
  return r;
}
- (void)drawRect:(NSRect)dirtyRect {
  (void)dirtyRect;
  shim_mac_content_t* r = [self liveRecord];
  if (!r || !r->owner_active || !r->visible) return;
  ++r->paint_count;
  CGFloat z = isfinite(r->zoom) && r->zoom > 0 ? r->zoom : 1;
  CGFloat unit = fmax(2, 4 * z), px = r->target_x, py = r->target_y;
  NSBezierPath* arrow = [NSBezierPath bezierPath];
  [arrow moveToPoint:NSMakePoint(px, py)];
  [arrow lineToPoint:NSMakePoint(px, py + 6 * unit)];
  [arrow lineToPoint:NSMakePoint(px + 2 * unit, py + 4 * unit)];
  [arrow lineToPoint:NSMakePoint(px + 4 * unit, py + 6 * unit)];
  [arrow lineToPoint:NSMakePoint(px + 5 * unit, py + 5 * unit)];
  [arrow lineToPoint:NSMakePoint(px + 3 * unit, py + 3 * unit)];
  [arrow lineToPoint:NSMakePoint(px + 6 * unit, py + 3 * unit)];
  [arrow closePath];
  [[NSColor colorWithCalibratedRed:0.09 green:0.30 blue:0.73 alpha:1] setFill];
  [arrow fill];
  [[NSColor whiteColor] setStroke];
  arrow.lineWidth = fmax(1, z);
  [arrow stroke];
  if (r->label && r->label_len > 0) {
    NSString* label = [NSString stringWithCharacters:(const unichar*)r->label
                                               length:(NSUInteger)r->label_len];
    NSFont* font = [NSFont systemFontOfSize:14 * z weight:NSFontWeightSemibold];
    NSDictionary* attrs = @{ NSFontAttributeName: font,
      NSForegroundColorAttributeName: [NSColor whiteColor] };
    NSSize text = [label sizeWithAttributes:attrs];
    CGFloat left = px + 7 * unit, top = py + 3 * unit;
    CGFloat width = text.width + 4 * unit, height = text.height + 2 * unit;
    if (left + width > NSWidth(self.bounds)) left = NSWidth(self.bounds) - width;
    if (top + height > NSHeight(self.bounds)) top = NSHeight(self.bounds) - height;
    left = fmax(0, left); top = fmax(0, top);
    NSRect badge = NSMakeRect(left, top, width, height);
    [[NSColor colorWithCalibratedRed:0.09 green:0.30 blue:0.73 alpha:1] setFill];
    [[NSBezierPath bezierPathWithRoundedRect:badge xRadius:3 * z yRadius:3 * z] fill];
    [label drawAtPoint:NSMakePoint(left + 2 * unit, top + unit) withAttributes:attrs];
  }
}
@end

static int cursor_record(shim_mac_content_t* r) {
  if (!r) return 0;
  uint64_t incarnation = r->incarnation;
  int handle = r->handle, browser_id = r->browser_id;
  shim_mac_content_t* live = shim_mac_content_get(handle);
  if (![NSThread isMainThread]) { r->failure = "cursor_wrong_thread"; return 0; }
  if (!live || live != r || live->incarnation != incarnation ||
      live->browser_id != browser_id || incarnation == 0 || handle <= 0 ||
      !shim_slot_get(handle) ||
      (browser_id > 0 && shim_slot_get(handle)->browser_id != browser_id)) {
    r->failure = "cursor_record_identity";
    return 0;
  }
  return 1;
}

int shim_mac_cursor_present(shim_mac_content_t* r) {
  if (!cursor_record(r)) return 0;
  if (!r->owner_active || !r->visible || r->closing) {
    shim_mac_cursor_remove(r);
    return 1;
  }
  NSView* container = (NSView*)r->container;
  if (!container || !container.wantsLayer || ![container window]) {
    r->failure = "cursor_container_missing";
    return 0;
  }
  GormlinAgentCursorView* cursor = (GormlinAgentCursorView*)r->cursor;
  if (!cursor) {
    cursor = [[GormlinAgentCursorView alloc] initWithRecord:r];
    if (!cursor) { r->failure = "cursor_view_create"; return 0; }
    [container addSubview:cursor];
    r->cursor = cursor;
    [cursor release];
  }
  if ([cursor liveRecord] != r) { r->failure = "cursor_record_identity"; return 0; }
  cursor.frame = container.bounds;
  cursor.hidden = NO;
  cursor.needsDisplay = YES;
  return 1;
}

void shim_mac_cursor_remove(shim_mac_content_t* r) {
  if (!cursor_record(r)) return;
  NSView* cursor = (NSView*)r->cursor;
  r->cursor = NULL;
  if (cursor) { [cursor setHidden:YES]; [cursor removeFromSuperview]; }
}
