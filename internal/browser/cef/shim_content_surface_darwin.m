//go:build darwin

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import <dispatch/dispatch.h>
#include <math.h>
#include "shim_presentation_mac.h"

@interface GormlinPageContainer : NSView {
  int handle_;
  uint64_t incarnation_;
}
- (id)initWithRecord:(shim_mac_content_t*)record;
- (shim_mac_content_t*)record;
@end

@implementation GormlinPageContainer
- (id)initWithRecord:(shim_mac_content_t*)r {
  if ((self = [super initWithFrame:NSMakeRect(0, 0, r->width, r->height)])) {
    handle_ = r->handle; incarnation_ = r->incarnation;
    [self setWantsLayer:YES];
    [self setHidden:YES];
    [self setAccessibilityElement:NO];
  }
  return self;
}
- (shim_mac_content_t*)record {
  shim_mac_content_t* r = shim_mac_content_get(handle_);
  return r && r->incarnation == incarnation_ ? r : NULL;
}
- (BOOL)isFlipped { return NO; }
- (BOOL)isOpaque { return NO; }
- (BOOL)acceptsFirstResponder { return NO; }
- (NSView*)hitTest:(NSPoint)point {
  shim_mac_content_t* r = [self record];
  if (!r || r->closing || [self isHidden]) return nil;
  NSPoint p = [self convertPoint:point fromView:[self superview]];
  if (!shim_mac_regions_contains(r, p.x, NSHeight([self bounds]) - p.y))
    return nil;
  return r->owner_active ? self : [super hitTest:point];
}
- (void)mouseDown:(NSEvent*)event { (void)event; }
- (void)mouseUp:(NSEvent*)event { (void)event; }
- (void)rightMouseDown:(NSEvent*)event { (void)event; }
- (void)rightMouseUp:(NSEvent*)event { (void)event; }
- (void)otherMouseDown:(NSEvent*)event { (void)event; }
- (void)otherMouseUp:(NSEvent*)event { (void)event; }
- (void)mouseDragged:(NSEvent*)event { (void)event; }
- (void)scrollWheel:(NSEvent*)event { (void)event; }
- (void)viewDidChangeBackingProperties {
  [super viewDidChangeBackingProperties];
  shim_mac_content_t* r = [self record];
  if (r && r->container) shim_mac_content_refresh(r);
}
@end

void* shim_mac_surface_create(shim_mac_content_t* r, void* shell_view) {
  if (![NSThread isMainThread] || !r || !shell_view) return NULL;
  NSView* container = [[GormlinPageContainer alloc] initWithRecord:r];
  [(NSView*)shell_view addSubview:container positioned:NSWindowAbove relativeTo:nil];
  return container; /* +1 registry ref; parent also owns a subview ref. */
}

void shim_mac_content_retry(shim_mac_content_t* r) {
  if (!r || r->closing || r->retry_scheduled) return;
  r->retry_scheduled = 1;
  int handle = r->handle, browser_id = r->browser_id;
  uint64_t incarnation = r->incarnation;
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 250 * NSEC_PER_MSEC),
      dispatch_get_main_queue(), ^{
    shim_mac_content_t* live = shim_mac_content_get(handle);
    if (!live || live->incarnation != incarnation || live->browser_id != browser_id)
      return;
    live->retry_scheduled = 0;
    if (!live->closing) shim_mac_content_refresh(live);
  });
}

int shim_mac_content_refresh(shim_mac_content_t* r) {
  if (![NSThread isMainThread] || !r || r->closing) return 0;
  NSView* container = (NSView*)r->container;
  NSView* parent = [container superview];
  if (r->geometry_pending) {
    [container setHidden:YES];
    shim_mac_cursor_remove(r);
    shim_mac_request_stage_rect();
    return 0;
  }
  const char* previous = r->failure;
  r->failure = "none";
  if (!container || !parent || ![container window]) r->failure = "content_parent_missing";
  if (!r->page) {
    cef_browser_t* browser = shim_table_get(r->handle);
    cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
    if (host) { r->page = host->get_window_handle(host); host->base.release(&host->base); }
    if (!r->page) r->failure = "content_page_missing";
  }
  [CATransaction begin];
  [CATransaction setDisableActions:YES];
  if (strcmp(r->failure, "none") == 0) {
    CGFloat y = [parent isFlipped] ? r->y : NSHeight([parent bounds]) - r->y - r->height;
    [container setFrame:NSMakeRect(r->x, y, r->width, r->height)];
    [(NSView*)r->page setFrame:[container bounds]];
    [(NSView*)r->page setHidden:NO]; /* Parent owns stage visibility. */
    if (!shim_mac_regions_apply(r) && strcmp(r->failure, "none") == 0)
      r->failure = "content_mask_failed";
  }
  r->presentation_ok = strcmp(r->failure, "none") == 0;
  [container setHidden:!r->visible || !r->presentation_ok];
  if (container && ![container isHidden]) r->ever_shown = 1;
  if (!r->visible || !r->presentation_ok) shim_mac_cursor_remove(r);
  if (r->presentation_ok && !shim_mac_cursor_present(r)) {
    goCefMacContentNote(SHIM_MAC_NOTE_CURSOR_REFRESH, r->handle, r->browser_id,
        (unsigned long long)r->geometry_revision, (char*)r->failure);
    shim_mac_content_retry(r); /* Decoration must not alter input readiness. */
  }
  [CATransaction commit];
  if (!r->presentation_ok) {
    if (!previous || strcmp(previous, r->failure) != 0)
      goCefMacContentNote(SHIM_MAC_NOTE_PRESENTATION_FAILED, r->handle, r->browser_id,
          (unsigned long long)r->geometry_revision, (char*)r->failure);
    shim_mac_content_retry(r);
  } else if (previous && strcmp(previous, "none") != 0) {
    goCefMacContentNote(SHIM_MAC_NOTE_PRESENTATION_RECOVERED, r->handle, r->browser_id,
        (unsigned long long)r->geometry_revision, (char*)previous);
  }
  return r->presentation_ok;
}

static int replace_holes(shim_mac_content_t* r, const shim_occlusion_rect_t* holes, int count) {
  if (count < 0 || (count > 0 && !holes) || (size_t)count > SIZE_MAX / sizeof(*holes)) return 0;
  shim_occlusion_rect_t* copy = count ? malloc((size_t)count * sizeof(*holes)) : NULL;
  if (count && !copy) {
    r->failure = "content_regions_allocation";
    r->geometry_pending = 1; r->presentation_ok = 0;
    [(NSView*)r->container setHidden:YES];
    shim_mac_cursor_remove(r);
    shim_mac_request_stage_rect();
    return 0;
  }
  if (count) memcpy(copy, holes, (size_t)count * sizeof(*holes));
  free(r->holes); r->holes = copy; r->hole_count = count;
  r->geometry_pending = 0;
  return 1;
}

int shim_mac_content_apply(int handle, int x, int y, int w, int h,
    const shim_occlusion_rect_t* holes, int count, double zoom, int visible) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r || r->closing || !isfinite(zoom) || zoom <= 0) return 0;
  if (w <= 0 || h <= 0) return !visible && shim_mac_content_show(handle, 0);
  if (!replace_holes(r, holes, count)) return 0;
  r->x = x; r->y = y; r->width = w; r->height = h;
  r->zoom = zoom; r->visible = visible != 0; ++r->geometry_revision;
  return shim_mac_content_refresh(r);
}

int shim_mac_content_set_bounds(int handle, int x, int y, int w, int h) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r || r->closing || w <= 0 || h <= 0) return 0;
  r->x = x; r->y = y; r->width = w; r->height = h; ++r->geometry_revision;
  shim_mac_content_refresh(r);
  return r->container != NULL;
}

int shim_mac_content_set_holes(int handle, const shim_occlusion_rect_t* holes, int count) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r || r->closing || !replace_holes(r, holes, count)) return 0;
  ++r->geometry_revision;
  return shim_mac_content_refresh(r);
}

int shim_mac_content_show(int handle, int visible) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (!r || r->closing) return 0;
  if (r->visible != (visible != 0)) ++r->geometry_revision;
  r->visible = visible != 0;
  shim_mac_content_refresh(r);
  /* A mask failure has its own cause/retry. It cannot veto tab selection. */
  return r->container != NULL;
}
