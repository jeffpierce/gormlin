//go:build darwin

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include <math.h>
#include "shim_presentation_mac.h"

typedef struct {
  CGRect rect;
  CGFloat radius;
} normalized_hole_t;

static int live_record(shim_mac_content_t* r) {
  if (!r) return 0;
  uint64_t incarnation = r->incarnation;
  int handle = r->handle, browser_id = r->browser_id;
  shim_mac_content_t* live = shim_mac_content_get(handle);
  if (![NSThread isMainThread]) { r->failure = "regions_wrong_thread"; return 0; }
  if (!live || live != r || live->incarnation != incarnation ||
      live->browser_id != browser_id || incarnation == 0 || handle <= 0 ||
      !shim_slot_get(handle) ||
      (browser_id > 0 && shim_slot_get(handle)->browser_id != browser_id)) {
    r->failure = "regions_record_identity";
    return 0;
  }
  return 1;
}

static int normalized_hole(shim_mac_content_t* r, int i,
                           normalized_hole_t* out) {
  const shim_occlusion_rect_t* h = &r->holes[i];
  if (h->width <= 0 || h->height <= 0) return 0;
  double left = fmax(0.0, h->x), top = fmax(0.0, h->y);
  double right = fmin((double)r->width, (double)h->x + h->width);
  double bottom = fmin((double)r->height, (double)h->y + h->height);
  if (right <= left || bottom <= top) return 0;
  CGFloat width = (CGFloat)h->width, height = (CGFloat)h->height;
  CGFloat radius = h->radius > 0 ? (CGFloat)h->radius : 0;
  CGFloat maxRadius = fmin(width, height) / 2.0;
  out->radius = fmin(radius, maxRadius);
  /* Retain the original rounded boundary when it crosses the stage edge;
   * the stage-sized bitmap clips paint, and contains only accepts stage points. */
  out->rect = CGRectMake(h->x, h->y, width, height);
  return 1;
}

static int contains_hole(const normalized_hole_t* h, double x, double y) {
  CGRect q = h->rect;
  if (x < CGRectGetMinX(q) || x >= CGRectGetMaxX(q) ||
      y < CGRectGetMinY(q) || y >= CGRectGetMaxY(q)) return 0;
  CGFloat radius = h->radius;
  if (radius <= 0) return 1;
  double left = CGRectGetMinX(q), right = CGRectGetMaxX(q);
  double top = CGRectGetMinY(q), bottom = CGRectGetMaxY(q);
  int leftSide = x < left + radius, rightSide = x >= right - radius;
  int topSide = y < top + radius, bottomSide = y >= bottom - radius;
  if (!(leftSide || rightSide) || !(topSide || bottomSide)) return 1;
  double cx = leftSide ? left + radius : right - radius;
  double cy = topSide ? top + radius : bottom - radius;
  double dx = x - cx, dy = y - cy;
  return dx * dx + dy * dy <= radius * radius;
}

int shim_mac_regions_contains(shim_mac_content_t* r, double x, double y) {
  if (!live_record(r)) return 0;
  if (!isfinite(x) || !isfinite(y) || r->width <= 0 || r->height <= 0) {
    r->failure = "regions_invalid_point";
    return 0;
  }
  if (r->hole_count < 0 || (r->hole_count && !r->holes)) {
    r->failure = "regions_invalid_geometry";
    return 0;
  }
  if (x < 0 || y < 0 || x >= r->width || y >= r->height) return 0;
  for (int i = 0; i < r->hole_count; ++i) {
    normalized_hole_t hole;
    if (normalized_hole(r, i, &hole) && contains_hole(&hole, x, y))
      return 0;
  }
  return 1;
}

int shim_mac_regions_apply(shim_mac_content_t* r) {
  if (!live_record(r)) return 0;
  if (r->width <= 0 || r->height <= 0 || r->hole_count < 0 ||
      (r->hole_count && !r->holes)) {
    r->failure = "regions_invalid_geometry";
    return 0;
  }
  NSView* container = (NSView*)r->container;
  NSWindow* window = [container window];
  if (!container || !window || !container.wantsLayer || !container.layer) {
    r->failure = "regions_container_layer_missing";
    return 0;
  }
  CGFloat scale = [window backingScaleFactor];
  if (!isfinite(scale) || scale <= 0) {
    r->failure = "regions_backing_scale_invalid";
    return 0;
  }
  NSString* key = [NSString stringWithFormat:@"gormlin-region-v1-%llu-%d-%d",
      (unsigned long long)r->geometry_revision, r->width, r->height];
  CALayer* existing = container.layer.mask;
  if (existing && [existing.name isEqualToString:key] &&
      existing.contentsScale == scale && r->backing_scale == scale) return 1;
  double pw = ceil((double)r->width * scale), ph = ceil((double)r->height * scale);
  if (pw < 1 || ph < 1 || pw > (double)SIZE_MAX || ph > (double)SIZE_MAX) {
    r->failure = "regions_mask_dimensions_overflow";
    return 0;
  }
  size_t pixelWidth = (size_t)pw, pixelHeight = (size_t)ph;
  if (pixelWidth > SIZE_MAX / pixelHeight) {
    r->failure = "regions_mask_dimensions_overflow";
    return 0;
  }
  CGBitmapInfo bitmapInfo = (CGBitmapInfo)kCGImageAlphaOnly;
  CGContextRef context = CGBitmapContextCreate(NULL, pixelWidth, pixelHeight,
      8, pixelWidth, NULL, bitmapInfo);
  if (!context) { r->failure = "regions_mask_context_create"; return 0; }
  CGContextScaleCTM(context, scale, scale);
  CGRect stage = CGRectMake(0, 0, r->width, r->height);
  CGContextSetGrayFillColor(context, 1, 1);
  CGContextFillRect(context, stage);
  CGContextSetBlendMode(context, kCGBlendModeClear);
  for (int i = 0; i < r->hole_count; ++i) {
    normalized_hole_t hole;
    if (!normalized_hole(r, i, &hole)) continue;
    CGRect nativeRect = CGRectMake(CGRectGetMinX(hole.rect),
        r->height - CGRectGetMaxY(hole.rect), CGRectGetWidth(hole.rect),
        CGRectGetHeight(hole.rect));
    CGPathRef path = CGPathCreateWithRoundedRect(nativeRect, hole.radius,
                                                 hole.radius, NULL);
    if (!path) {
      CGContextRelease(context);
      r->failure = "regions_hole_path_create";
      return 0;
    }
    CGContextAddPath(context, path);
    CGContextFillPath(context); /* Sequential clear is geometric union. */
    CGPathRelease(path);
  }
  CGImageRef image = CGBitmapContextCreateImage(context);
  CGContextRelease(context);
  if (!image) { r->failure = "regions_mask_image_create"; return 0; }
  CALayer* mask = [[CALayer alloc] init];
  if (!mask) { CGImageRelease(image); r->failure = "regions_mask_layer_create"; return 0; }
  mask.frame = container.bounds;
  mask.name = key;
  mask.contentsScale = scale;
  mask.contentsGravity = kCAGravityResize;
  mask.contents = (__bridge id)image;
  CGImageRelease(image);
  container.layer.mask = mask;
  [mask release];
  r->backing_scale = scale;
  return 1;
}
