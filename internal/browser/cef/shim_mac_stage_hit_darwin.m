//go:build darwin

#import <AppKit/AppKit.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <stdio.h>
#include <string.h>
#include "shim_mac_stage_private.h"

/* While a page is on stage the shell window's Views tree is [shell
 * BrowserView, stage panel > page BrowserView] and the panel fills the window.
 * Chromium's BridgedContentView hitTest: asks Views first; Views names the
 * panel (not a NativeViewHost) for every point outside the page, so AppKit
 * would hand Chat clicks to the Views root, which drops them. Inside the stage
 * rect AppKit picks the page's NSView even where a shell overlay (menu,
 * popover) shows through the mask. The shell content view gets a per-instance
 * subclass, as KVO does, whose hitTest: keeps Chromium's answer inside the
 * page's visible region (stage rect minus holes) and otherwise answers with
 * the shell's own NSView under the point. With nothing on stage it is
 * Chromium's answer unchanged. */

static Class g_base_class, g_routed_class;

static NSPoint stage_local(NSView* native, NSPoint p) {
  return NSMakePoint(p.x, [native isFlipped] ? p.y : NSHeight([native bounds]) - p.y);
}

int shim_mac_stage_point_visible(NSView* native, NSPoint point) {
  shim_mac_content_t* r = shim_mac_content_get(g_mac_stage.handle);
  if (!native || !shim_mac_stage_holds(r) || !NSPointInRect(point, [native bounds])) return 0;
  NSPoint s = stage_local(native, point);
  return shim_mac_regions_contains(r, s.x, s.y);
}

/* AppKit's own front-to-back search, without the staged page. */
static NSView* shell_hit(NSView* content, NSPoint in_content, NSView* page) {
  for (NSView* v in [[content subviews] reverseObjectEnumerator]) {
    if (v == page || [v isHidden]) continue;
    NSView* hit = [v hitTest:in_content];
    if (hit) return hit;
  }
  return nil;
}

static const char* hit_kind(NSView* content, NSView* page, NSView* hit) {
  if (!hit) return "none";
  if (hit == content) return "views_root";
  return hit == page || [hit isDescendantOf:page] ? "page" : "shell";
}

/* One DEBUG receipt per mouse-down while a page is on stage: where the click
 * landed in stage coordinates and which surface the routing gave it. AppKit
 * and Chromium hit-test the same event more than once; the first is logged. */
static NSTimeInterval g_routed_event;

static NSView* routed(NSView* content, NSView* page, NSPoint in_page, NSView* result,
                      const char* decision) {
  NSEvent* e = [NSApp currentEvent];
  NSEventType t = e ? [e type] : NSEventTypeApplicationDefined;
  if ((t != NSEventTypeLeftMouseDown && t != NSEventTypeRightMouseDown &&
       t != NSEventTypeOtherMouseDown) || [e timestamp] == g_routed_event) return result;
  g_routed_event = [e timestamp];
  if (!goCefBrowserDebugEnabled()) return result;
  NSPoint s = stage_local(page, in_page);
  shim_mac_stage_note("stage_hit_route", shim_mac_content_get(g_mac_stage.handle), 0,
      "debug: event=%s stage_point=%.0f,%.0f decision=%s result=%s",
      t == NSEventTypeLeftMouseDown ? "left_mouse_down" : "other_mouse_down", s.x, s.y,
      decision, hit_kind(content, page, result));
  return result;
}

static NSView* route(NSView* content, NSPoint point, NSView* target) {
  NSView* page = g_mac_stage.native;
  if (!g_mac_stage.handle || !page || [page window] != [content window]) return target;
  NSPoint in_content = [content convertPoint:point fromView:[content superview]];
  NSPoint in_page = [page convertPoint:in_content fromView:content];
  if (shim_mac_stage_point_visible(page, in_page))
    return routed(content, page, in_page, target, "page_visible_region");
  int page_target = target && (target == page || [target isDescendantOf:page]);
  if (target && target != content && !page_target)
    return routed(content, page, in_page, target, "already_shell");
  NSView* shell = shell_hit(content, in_content, page);
  return routed(content, page, in_page, shell ? shell : (page_target ? nil : target),
                shell ? "rerouted_to_shell" : "no_shell_view_under_point");
}

static NSView* routed_hit_test(id self, SEL cmd, NSPoint point) {
  struct objc_super base = {.receiver = self, .super_class = g_base_class};
  NSView* target = ((NSView* (*)(struct objc_super*, SEL, NSPoint))objc_msgSendSuper)(
      &base, cmd, point);
  return route((NSView*)self, point, target);
}

/* Chromium's own class checks keep seeing BridgedContentView. */
static Class routed_class(id self, SEL cmd) {
  (void)self; (void)cmd;
  return g_base_class;
}

int shim_mac_stage_hit_install(NSView* content, const char** cause) {
  if (!content) { *cause = "shell_content_view_missing"; return 0; }
  Class cls = object_getClass(content);
  if (g_routed_class && cls == g_routed_class) return 1;
  if (g_routed_class && cls != g_base_class) { *cause = "shell_content_view_class_changed"; return 0; }
  if (!g_routed_class) {
    Method m = class_getInstanceMethod(cls, @selector(hitTest:));
    if (!m) { *cause = "hit_test_method_missing"; return 0; }
    char name[256];
    snprintf(name, sizeof(name), "GormlinStageRouted_%s", class_getName(cls));
    Class sub = objc_getClass(name);
    if (!sub) {
      sub = objc_allocateClassPair(cls, name, 0);
      if (!sub) { *cause = "routed_class_allocation_failed"; return 0; }
      class_addMethod(sub, @selector(hitTest:), (IMP)routed_hit_test, method_getTypeEncoding(m));
      class_addMethod(sub, @selector(class), (IMP)routed_class, "#@:");
      objc_registerClassPair(sub);
    }
    g_base_class = cls;
    g_routed_class = sub;
  }
  object_setClass(content, g_routed_class);
  return 1;
}

/* Stage-local top-left DIP -> the point NSWindow hands the content view. */
static const char* probe(NSView* content, NSView* page, double sx, double sy) {
  NSPoint in_page = NSMakePoint(sx, [page isFlipped] ? sy : NSHeight([page bounds]) - sy);
  NSPoint in_content = [content convertPoint:in_page fromView:page];
  return hit_kind(content, page, [content hitTest:[content convertPoint:in_content
                                                                 toView:[content superview]]]);
}

void shim_mac_stage_hit_probe(shim_mac_content_t* r, const char* when, int debug) {
  if (debug && !goCefBrowserDebugEnabled()) return;
  NSView* content = shim_mac_stage_shell_content();
  NSView* page = g_mac_stage.native;
  if (!r || !content || !page || [page window] != [content window]) return;
  double w = r->width, h = r->height;
  const char* inside = "no_visible_sample";
  double samples[3][2] = {{w / 2, h / 2}, {w / 4, h - 8}, {w - 8, h / 4}};
  for (int i = 0; i < 3; ++i) {
    if (!shim_mac_regions_contains(r, samples[i][0], samples[i][1])) continue;
    inside = probe(content, page, samples[i][0], samples[i][1]);
    break;
  }
  const char* outside = "no_shell_margin";
  if (r->x >= 8) outside = probe(content, page, -r->x / 2.0, h / 2);
  else if (r->y >= 8) outside = probe(content, page, w / 2, -r->y / 2.0);
  char holes[200] = "";
  size_t used = 0;
  for (int i = 0; i < r->hole_count && i < 6 && used < sizeof(holes) - 24; ++i) {
    const shim_occlusion_rect_t* o = &r->holes[i];
    int n = snprintf(holes + used, sizeof(holes) - used, "%s%s", i ? "," : "",
                     probe(content, page, o->x + o->width / 2.0, o->y + o->height / 2.0));
    if (n > 0) used += (size_t)n;
  }
  int expected = (strcmp(inside, "page") == 0 || strcmp(inside, "no_visible_sample") == 0) &&
      (strcmp(outside, "shell") == 0 || strcmp(outside, "no_shell_margin") == 0) &&
      strstr(holes, "page") == NULL && strstr(holes, "views_root") == NULL &&
      strstr(holes, "none") == NULL;
  shim_mac_stage_note("stage_hit_probe", r, 0,
      "%swhen=%s inside=%s outside=%s holes=%d hole_hits=[%s] routed=%d content_class=%s",
      expected ? (debug ? "debug: " : "") : "warn: ", when, inside, outside, r->hole_count, holes,
      object_getClass(content) == g_routed_class ? 1 : 0, class_getName(g_base_class));
}
