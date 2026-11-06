//go:build darwin

#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <dlfcn.h>
#include <stdarg.h>
#include <stdio.h>
#include "shim_mac_stage_private.h"

/* The shell stage panel, its box layout, and the focus and hit questions the
 * shell key code asks about the page on stage. */
shim_mac_stage_t g_mac_stage;

void shim_mac_stage_note(const char* action, shim_mac_content_t* r, int handle,
                         const char* fmt, ...) {
  char d[1024];
  va_list ap;
  va_start(ap, fmt);
  vsnprintf(d, sizeof(d), fmt, ap);
  va_end(ap);
  if (r) shim_mac_page_receipt_record(action, r, d);
  else shim_mac_page_receipt(action, handle, 0, 0, 0, 0, 0, 0, d);
}

void shim_mac_stage_refuse(shim_mac_content_t* r, const char* step, const char* cause) {
  if (!g_mac_stage.disabled) g_mac_stage.disabled = step;
  NSLog(@"[gormlin cef mac stage] refused step=%s cause=%s", step, cause);
  shim_mac_stage_note("stage_refused", r, 0,
                      "warn: step=%s cause=%s effect=own_window_path_for_rest_of_session",
                      step, cause);
}

NSWindow* shim_mac_stage_shell_window(void) {
  if (!g_window || !g_window->get_window_handle) return nil;
  NSView* v = (NSView*)g_window->get_window_handle(g_window);
  return v ? [v window] : nil;
}

/* The view NSWindow hit-tests: Chromium's BridgedContentView. */
NSView* shim_mac_stage_shell_content(void) {
  return [shim_mac_stage_shell_window() contentView];
}

void shim_mac_stage_frame_text(NSView* v, char* buf, size_t n) {
  if (!v) { snprintf(buf, n, "none"); return; }
  NSRect f = [v frame];
  snprintf(buf, n, "%.0f,%.0f,%.0fx%.0f", NSMinX(f), NSMinY(f), NSWidth(f), NSHeight(f));
}

typedef cef_panel_t* (*panel_create_t)(cef_panel_delegate_t*);

/* One transparent panel, the shell window's second FillLayout child, so it
 * fills the window above the shell BrowserView. Created on first use, with
 * the shell content view's hit routing; without that routing Chat would stop
 * taking clicks while a page is on stage, so a failure keeps own windows. */
int shim_mac_stage_panel_ensure(shim_mac_content_t* r) {
  if (g_mac_stage.panel) return 1;
  if (!g_window) { shim_mac_stage_refuse(r, "panel_create", "shell_window_missing"); return 0; }
  const char* cause = "none";
  if (!shim_mac_stage_hit_install(shim_mac_stage_shell_content(), &cause)) {
    shim_mac_stage_refuse(r, "hit_install", cause);
    return 0;
  }
  /* The framework is loaded RTLD_GLOBAL (shim_core_darwin.c). */
  panel_create_t create = (panel_create_t)dlsym(RTLD_DEFAULT, "cef_panel_create");
  if (!create) {
    shim_mac_stage_refuse(r, "panel_create", "cef_panel_create_symbol_missing");
    return 0;
  }
  cef_panel_t* panel = create(NULL);
  if (!panel) {
    shim_mac_stage_refuse(r, "panel_create", "cef_panel_create_returned_null");
    return 0;
  }
  size_t before = g_window->base.get_child_view_count(&g_window->base);
  panel->base.base.add_ref(&panel->base.base); /* add_child_view consumes one */
  g_window->base.add_child_view(&g_window->base, &panel->base);
  size_t after = g_window->base.get_child_view_count(&g_window->base);
  int attached = panel->base.is_attached(&panel->base);
  g_window->base.layout(&g_window->base);
  cef_rect_t b = panel->base.get_bounds(&panel->base);
  unsigned int bg = (unsigned int)panel->base.get_background_color(&panel->base);
  if (!attached) {
    panel->base.base.release(&panel->base.base);
    shim_mac_stage_refuse(r, "panel_attach", "panel_not_attached_after_add_child_view");
    return 0;
  }
  g_mac_stage.panel = panel; /* keeps the create ref */
  NSView* content = shim_mac_stage_shell_content();
  shim_mac_stage_note("stage_panel_created", NULL, g_shell_handle,
      "shell_children=%zu->%zu attached=%d panel_bounds=%d,%d,%dx%d background=0x%08x"
      " hit_routing=installed content_class=%s window_handle_is_content=%d",
      before, after, attached, b.x, b.y, b.width, b.height, bg,
      class_getName(object_getClass(content)),
      (NSView*)g_window->get_window_handle(g_window) == content ? 1 : 0);
  return 1;
}

static int max0(int v) { return v > 0 ? v : 0; }

/* Stage rect (shell DIP, top-left) -> insets of the panel's box layout; the
 * one child (default_flex 1, cross-axis stretch) fills what is inside. While
 * the window is resized the panel follows it and the insets hold, so the page
 * tracks the window edge before the shell's next stage rect arrives. The
 * receipt is INFO when forced (a move), DEBUG for every later change. */
int shim_mac_stage_layout(shim_mac_content_t* r, int force) {
  cef_panel_t* panel = g_mac_stage.panel;
  if (!panel || !r) return 0;
  cef_rect_t pb = panel->base.get_bounds(&panel->base);
  const char* basis = "panel";
  if (pb.width <= 0 || pb.height <= 0) {
    NSView* sv = shim_mac_stage_shell_content();
    pb.width = sv ? (int)NSWidth([sv bounds]) : 0;
    pb.height = sv ? (int)NSHeight([sv bounds]) : 0;
    basis = "shell_view";
  }
  cef_insets_t in = {max0(r->y), max0(r->x), max0(pb.height - r->y - r->height),
                     max0(pb.width - r->x - r->width)};
  if (!force && g_mac_stage.insets_valid &&
      memcmp(&in, &g_mac_stage.insets, sizeof(in)) == 0) return 1;
  cef_box_layout_settings_t s;
  memset(&s, 0, sizeof(s));
  s.size = sizeof(s);
  s.horizontal = 0;
  s.inside_border_insets = in;
  s.main_axis_alignment = CEF_AXIS_ALIGNMENT_START;
  s.cross_axis_alignment = CEF_AXIS_ALIGNMENT_STRETCH;
  s.default_flex = 1;
  cef_box_layout_t* layout = panel->set_to_box_layout(panel, &s);
  if (!layout) {
    shim_mac_stage_note("stage_bounds", r, 0, "warn: set_to_box_layout_returned_null");
    return 0;
  }
  layout->base.base.release(&layout->base.base);
  panel->layout(panel);
  g_mac_stage.insets = in;
  g_mac_stage.insets_valid = 1;
  if (!force && !goCefBrowserDebugEnabled()) return 1;
  char nf[64];
  shim_mac_stage_frame_text(g_mac_stage.native, nf, sizeof(nf));
  shim_mac_stage_note("stage_bounds", r, 0,
      "%sbasis=%s %dx%d insets=t%d,l%d,b%d,r%d native_frame=%s geometry_revision=%llu",
      force ? "" : "debug: ", basis, pb.width, pb.height, in.top, in.left, in.bottom,
      in.right, nf, (unsigned long long)r->geometry_revision);
  return 1;
}

/* Typing into the page on stage: the shell window key, Views focus on the
 * page BrowserView. shim_focus then focuses the browser host. */
void shim_mac_stage_focus(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  shim_mac_page_window_t* pw = g_mac_stage.pw;
  if (!shim_mac_stage_holds(r) || !shim_mac_page_registry_has(pw) || !pw->view) return;
  NSWindow* sw = shim_mac_stage_shell_window();
  int was_key = sw && [sw isKeyWindow];
  if (sw && !was_key) [sw makeKeyWindow];
  pw->view->base.request_focus(&pw->view->base);
  shim_mac_stage_note("stage_focus", r, 0, "shell_was_key=%d shell_key_now=%d responder_in_page=%d",
      was_key, sw && [sw isKeyWindow], shim_mac_stage_owns_responder());
}

int shim_mac_stage_owns_responder(void) {
  NSView* native = g_mac_stage.native;
  NSWindow* sw = shim_mac_stage_shell_window();
  if (!native || !sw || [native window] != sw) return 0;
  NSResponder* fr = [sw firstResponder];
  return [fr isKindOfClass:[NSView class]] && [(NSView*)fr isDescendantOf:native];
}

/* Whether a mouse event in the shell window lands on the page on stage: the
 * same visible region (stage rect minus holes) the hit routing uses. */
int shim_mac_stage_hit(void* ns_event) {
  NSEvent* e = (NSEvent*)ns_event;
  NSView* native = g_mac_stage.native;
  NSWindow* sw = shim_mac_stage_shell_window();
  if (!e || !native || !sw || [e window] != sw || [native window] != sw) return 0;
  return shim_mac_stage_point_visible(native,
      [native convertPoint:[e locationInWindow] fromView:nil]);
}

/* Shell on_window_destroyed: drop the panel ref and the stage. The content
 * view keeps its routing subclass, which answers as Chromium does with
 * nothing on stage. */
void shim_mac_stage_shell_destroyed(void) {
  if (g_mac_stage.handle)
    shim_mac_stage_note("stage_shell_destroyed", NULL, g_mac_stage.handle,
                        "warn: cause=shell_window_destroyed_with_page_on_stage");
  [g_mac_stage.native release];
  cef_panel_t* panel = g_mac_stage.panel;
  const char* disabled = g_mac_stage.disabled;
  memset(&g_mac_stage, 0, sizeof(g_mac_stage));
  g_mac_stage.disabled = disabled;
  if (panel) panel->base.base.release(&panel->base.base);
}
