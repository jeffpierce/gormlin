//go:build darwin

#import <AppKit/AppKit.h>
#include <stdio.h>
#include "shim_mac_stage_private.h"

/* One shareable Gormlin window on macOS (Jeff, 2026-11-04 14:40). A page
 * window is its own NSWindow, so a screen-share picker listed it as a second
 * "Gormlin" window, and a share of it froze when a tab switch ordered it out.
 * A CEF overlay is no answer: on macOS it is a TYPE_CONTROL child Widget, its
 * own child NSWindow. A plain child view is drawn in the shell's own NSWindow,
 * because Views attaches the page's web-contents NSView under the shell
 * content view. So the selected normal page's Chrome-style BrowserView becomes
 * the only child of the shell stage panel (shim_mac_stage_panel_darwin.m)
 * while it is shown, and goes back to its own (ordered out) page window when
 * hidden. A Chrome window hosts at most one Chrome BrowserView; CEF enforces
 * that only when a browser is created, which happens in the page window.
 * add_child_view moves an attached view between parents directly
 * (CefPanelImpl::AddChildView reparents), so remove_child_view, recorded as
 * crashing libcef in 6758d8c7, is never called. Chromium's WebContentsViewCocoa
 * follows its NSView into the new window as in a tab drag. Each move logs the
 * browser id before and after; NSLog brackets each CEF move call so a crash
 * names its step. */

static int view_browser_id(cef_browser_view_t* view) {
  cef_browser_t* b = view ? view->get_browser(view) : NULL;
  int id = b ? b->get_identifier(b) : -1;
  if (b) b->base.release(&b->base);
  return id;
}

/* The NSWindow of the CEF Window that currently hosts view, or nil. */
static NSWindow* view_ns_window(cef_browser_view_t* view) {
  cef_window_t* w = view->base.get_window(&view->base);
  if (!w) return nil;
  NSView* v = w->get_window_handle ? (NSView*)w->get_window_handle(w) : nil;
  w->base.base.base.release(&w->base.base.base);
  return v ? [v window] : nil;
}

static size_t children(cef_panel_t* panel) {
  return panel ? panel->get_child_view_count(panel) : 0;
}

static const char* window_name(NSWindow* w, NSWindow* own) {
  if (!w) return "none";
  if (w == shim_mac_stage_shell_window()) return "shell";
  return w == own ? "own_page_window" : "other";
}

/* The page's NSViews that were under its own window's content view and now
 * sit in target: the web contents Views reattached on the move. */
static NSView* moved_native(NSArray* before, NSWindow* target, int* count) {
  NSView* found = nil;
  *count = 0;
  for (NSView* v in before) {
    if ([v window] != target) continue;
    if (!found) found = v;
    ++*count;
  }
  return found;
}

static void hold(shim_mac_content_t* r, shim_mac_page_window_t* pw, NSView* native) {
  g_mac_stage.handle = r->handle;
  g_mac_stage.incarnation = r->incarnation;
  g_mac_stage.pw = pw;
  g_mac_stage.native = [native retain];
  g_mac_stage.probed_holes = -1;
}

static void stage_return(shim_mac_content_t* r, const char* why) {
  shim_mac_page_window_t* pw = g_mac_stage.pw;
  int handle = g_mac_stage.handle;
  NSView* native = g_mac_stage.native;
  g_mac_stage.handle = 0;
  g_mac_stage.incarnation = 0;
  g_mac_stage.pw = NULL;
  g_mac_stage.native = nil;
  g_mac_stage.insets_valid = 0;
  if (r) shim_mac_cursor_remove(r);
  if (native && [native layer]) [native layer].mask = nil;
  if (!pw || !shim_mac_page_registry_has(pw) || pw->destroyed || !pw->window || !pw->view) {
    shim_mac_stage_note("stage_return_impossible", r, handle,
        "warn: why=%s cause=page_window_gone effect=view_left_in_shell_panel", why);
    if (r) r->container = r->page = NULL;
    [native release];
    shim_mac_window_census("after_stage_return_impossible", handle);
    return;
  }
  NSWindow* own = (NSWindow*)pw->ns_window;
  int id_before = view_browser_id(pw->view);
  size_t pc0 = children(g_mac_stage.panel), oc0 = children(&pw->window->base);
  NSLog(@"[gormlin cef mac stage] return add_child_view begin handle=%d why=%s", handle, why);
  pw->view->base.base.add_ref(&pw->view->base.base); /* add_child_view consumes one */
  pw->window->base.add_child_view(&pw->window->base, &pw->view->base);
  pw->window->base.layout(&pw->window->base);
  NSLog(@"[gormlin cef mac stage] return add_child_view end handle=%d", handle);
  NSWindow* now = view_ns_window(pw->view);
  int id_after = view_browser_id(pw->view);
  size_t pc1 = children(g_mac_stage.panel), oc1 = children(&pw->window->base);
  int native_home = native && own && [native window] == own;
  if (r) {
    r->container = r->page = own ? [own contentView] : NULL;
    ++r->geometry_revision;
  }
  [native release];
  shim_mac_stage_note("stage_return", r, handle,
      "%saction=return_to_own_window why=%s browser_id_before=%d after=%d same_browser=%d"
      " cef_window=%s native_in_own_window=%d panel_children=%zu->%zu own_window_children=%zu->%zu",
      now == own && native_home ? "" : "warn: ", why, id_before, id_after,
      id_before == id_after, window_name(now, own), native_home, pc0, pc1, oc0, oc1);
  shim_mac_window_census("after_stage_return", handle);
}

static int stage_add(shim_mac_content_t* r, shim_mac_page_window_t* pw) {
  NSWindow* sw = shim_mac_stage_shell_window();
  NSWindow* own = (NSWindow*)pw->ns_window;
  if (!sw || !own) { shim_mac_stage_refuse(r, "add_preflight", "native_window_missing"); return 0; }
  if (!shim_mac_stage_panel_ensure(r)) return 0;
  int id_before = view_browser_id(pw->view);
  NSArray* before = [[[own contentView] subviews] copy];
  size_t pc0 = children(g_mac_stage.panel), oc0 = children(&pw->window->base);
  if (!shim_mac_stage_layout(r, 1)) { /* insets before the child, so it never fills */
    [before release];
    shim_mac_stage_refuse(r, "add_layout", "set_to_box_layout_failed");
    return 0;
  }
  NSLog(@"[gormlin cef mac stage] add_child_view begin handle=%d browser_id=%d", r->handle, id_before);
  pw->view->base.base.add_ref(&pw->view->base.base); /* add_child_view consumes one */
  g_mac_stage.panel->add_child_view(g_mac_stage.panel, &pw->view->base);
  g_mac_stage.panel->layout(g_mac_stage.panel);
  NSLog(@"[gormlin cef mac stage] add_child_view end handle=%d", r->handle);
  int id_after = view_browser_id(pw->view);
  NSWindow* now = view_ns_window(pw->view);
  size_t pc1 = children(g_mac_stage.panel), oc1 = children(&pw->window->base);
  int moved = 0;
  NSView* native = moved_native(before, sw, &moved);
  [before release];
  const char* step = now != sw ? "add_view_not_in_shell_window"
                   : !native ? "add_native_view_not_in_shell"
                   : id_after <= 0 ? "add_browser_missing_after_move" : NULL;
  if (step) {
    shim_mac_stage_note("stage_add_failed", r, 0,
        "warn: step=%s browser_id_before=%d after=%d cef_window=%s native_moved=%d"
        " panel_children=%zu->%zu own_window_children=%zu->%zu",
        step, id_before, id_after, window_name(now, own), moved, pc0, pc1, oc0, oc1);
    if (now != own) { /* put the view back where it came from */
      hold(r, pw, native);
      stage_return(r, "add_failed_fallback");
    }
    shim_mac_stage_refuse(r, step, "see_stage_add_failed");
    return 0;
  }
  shim_mac_cursor_remove(r);
  NSView* old = (NSView*)r->container;
  if (old && [old layer]) [old layer].mask = nil;
  int had_layer = [native wantsLayer] ? 1 : 0;
  if (!had_layer) [native setWantsLayer:YES]; /* the mask and cursor need it */
  [native setHidden:NO];
  hold(r, pw, native);
  r->container = r->page = native;
  ++r->geometry_revision;
  const char* failure = r->failure;
  int masked = shim_mac_regions_apply(r);
  const char* mask_cause = r->failure;
  r->failure = failure; /* this refresh's verdict is already taken */
  char nf[64];
  shim_mac_stage_frame_text(native, nf, sizeof(nf));
  shim_mac_stage_note("stage_add", r, 0,
      "action=shell_add browser_id_before=%d after=%d same_browser=%d cef_window=shell"
      " panel_children=%zu->%zu own_window_children=%zu->%zu native_moved=%d native_class=%s"
      " superview=%s native_frame=%s flipped=%d had_layer=%d holes=%d mask=%d mask_cause=%s",
      id_before, id_after, id_before == id_after, pc0, pc1, oc0, oc1, moved,
      [NSStringFromClass([native class]) UTF8String],
      [NSStringFromClass([[native superview] class]) UTF8String], nf, [native isFlipped] ? 1 : 0,
      had_layer, r->hole_count, masked, masked ? "none" : mask_cause);
  shim_mac_stage_hit_probe(r, "after_stage_add", 0);
  g_mac_stage.probed_holes = r->hole_count;
  shim_mac_stage_watch_install();
  shim_mac_window_census("after_stage_add", r->handle);
  shim_mac_window_census_settled("after_stage_add", r->handle);
  return 1;
}

int shim_mac_stage_holds(const shim_mac_content_t* r) {
  return r && g_mac_stage.handle != 0 && g_mac_stage.handle == r->handle &&
         g_mac_stage.incarnation == r->incarnation;
}

int shim_mac_stage_show(shim_mac_content_t* r) {
  if (!r || r->closing || ![NSThread isMainThread] || g_mac_stage.disabled) return 0;
  shim_slot_t* slot = shim_slot_get(r->handle);
  /* A secure page keeps its own NSWindowSharingNone window. */
  if (!slot || slot->context_kind != SHIM_CONTEXT_CONTENT) return 0;
  shim_mac_page_window_t* pw = (shim_mac_page_window_t*)r->pw;
  if (!pw || !pw->view || !pw->window || !pw->ns_window || pw->closing || pw->destroyed) return 0;
  if (shim_mac_stage_holds(r)) { shim_mac_stage_sync(r); return 1; }
  if (r->browser_id <= 0) return -1; /* its page window has not created the browser yet */
  if (g_mac_stage.handle) { /* at most one Chrome BrowserView in the shell window */
    shim_mac_content_t* holder = shim_mac_content_get(g_mac_stage.handle);
    if (holder && holder->incarnation != g_mac_stage.incarnation) holder = NULL;
    stage_return(holder, "evicted_by_newer_selection");
  }
  return stage_add(r, pw);
}

void shim_mac_stage_release(shim_mac_content_t* r, const char* why) {
  if (![NSThread isMainThread] || !shim_mac_stage_holds(r)) return;
  stage_return(r, why ? why : "release");
}

/* Stage rect -> panel insets. A change in the hole count (a shell menu or
 * popover opened or closed over the page) re-probes the hit routing at INFO;
 * other geometry changes probe at DEBUG. */
int shim_mac_stage_sync(shim_mac_content_t* r) {
  if (!shim_mac_stage_holds(r) || !shim_mac_stage_layout(r, 0)) return 0;
  int holes_changed = r->hole_count != g_mac_stage.probed_holes;
  shim_mac_stage_hit_probe(r, holes_changed ? "holes_changed" : "geometry", !holes_changed);
  if (holes_changed) g_mac_stage.probed_holes = r->hole_count;
  return 1;
}
