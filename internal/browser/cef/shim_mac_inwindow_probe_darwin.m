//go:build darwin

#import <AppKit/AppKit.h>
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>
#include "shim_views_private.h"
#include "shim_mac_inwindow_probe.h"
#include "include/capi/views/cef_box_layout_capi.h"
#include "include/capi/views/cef_panel_capi.h"

/* The shell window is Chrome style (cef_types_runtime.h: a Chrome-style
 * Window hosts one Chrome-style and many Alloy-style BrowserViews). Its
 * contents: [stage panel > Chrome-style page] then the Alloy shell view; the
 * panel is reordered last so the page's NSView sorts above the shell's. */

extern int shim_utf8_to_utf16(const char*, unsigned short*, int);
typedef cef_panel_t* (*fp_panel_create_t)(cef_panel_delegate_t*);

static cef_panel_t* g_stage;
static cef_browser_view_t* g_page;
static int g_owner;
static int g_shown = -1;

static const char* probe_url(void) {
  const char* url = getenv("GORMLIN_SPIKE_INWINDOW_URL");
  return url && *url ? url : NULL;
}

int shim_mac_inwindow_probe_enabled(void) { return probe_url() != NULL; }

static cef_runtime_style_t CEF_CALLBACK probe_style(cef_browser_view_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_CHROME;
}

static cef_chrome_toolbar_type_t CEF_CALLBACK probe_toolbar(
    cef_browser_view_delegate_t* self, cef_browser_view_t* view) {
  (void)self; (void)view;
  return CEF_CTT_NONE;
}

static void CEF_CALLBACK probe_created(cef_browser_view_delegate_t* self,
    cef_browser_view_t* view, cef_browser_t* browser) {
  (void)self;
  NSLog(@"[gormlin inwindow probe] browser_created id=%d view_style=%d",
        browser ? browser->get_identifier(browser) : 0,
        view ? (int)view->get_runtime_style(view) : -1);
}

static void layout_stage(int left, int top, int right, int bottom) {
  cef_box_layout_settings_t s;
  memset(&s, 0, sizeof(s));
  s.size = sizeof(s);
  s.inside_border_insets.top = top;
  s.inside_border_insets.left = left;
  s.inside_border_insets.bottom = bottom;
  s.inside_border_insets.right = right;
  s.main_axis_alignment = CEF_AXIS_ALIGNMENT_START;
  s.cross_axis_alignment = CEF_AXIS_ALIGNMENT_STRETCH;
  s.default_flex = 1;
  cef_box_layout_t* layout = g_stage->set_to_box_layout(g_stage, &s);
  if (layout) layout->base.base.release(&layout->base.base);
  g_stage->layout(g_stage);
}

static void show_page(int visible, const char* why) {
  if (g_shown == visible) return;
  g_shown = visible;
  g_page->base.set_visible(&g_page->base, visible);
  NSLog(@"[gormlin inwindow probe] page_visible=%d owner=%d why=%s", visible, g_owner, why);
}

int shim_mac_inwindow_probe_attach(cef_window_t* window) {
  const char* url = probe_url();
  fp_panel_create_t panel_create =
      (fp_panel_create_t)dlsym(RTLD_DEFAULT, "cef_panel_create");
  cef_request_context_t* context = shim_context_for_kind(SHIM_CONTEXT_CONTENT);
  if (!url || !window || !panel_create || !context) {
    NSLog(@"[gormlin inwindow probe] attach_refused url=%d panel_api=%d context=%d",
          url != NULL, panel_create != NULL, context != NULL);
    return 0;
  }
  g_stage = panel_create(NULL);
  if (!g_stage) return 0;
  g_stage->base.base.add_ref(&g_stage->base.base); /* add_child_view consumes one */
  window->base.add_child_view(&window->base, &g_stage->base);
  cef_browser_view_delegate_t* delegate =
      (cef_browser_view_delegate_t*)shim_rc_new(sizeof(*delegate));
  if (!delegate) return 0;
  delegate->get_browser_runtime_style = probe_style;
  delegate->get_chrome_toolbar_type = probe_toolbar;
  delegate->on_browser_created = probe_created;
  unsigned short wide[2048];
  int n = shim_utf8_to_utf16(url, wide, (int)(sizeof(wide) / sizeof(wide[0])));
  cef_string_t target = {0};
  shim_set_str(&target, wide, n > 0 ? n : 0);
  cef_browser_settings_t settings;
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  settings.background_color = 0xFFFFFFFF;
  shim_client_init(); /* the shell view, created after this, is the usual first caller */
  cef_client_t* client = shim_client();
  client->base.add_ref(&client->base);
  context->base.base.add_ref(&context->base.base);
  g_page = p_cef_browser_view_create(client, &target, &settings, NULL, context, delegate);
  if (!g_page) {
    NSLog(@"[gormlin inwindow probe] attach_failed cause=browser_view_create_failed");
    return 0;
  }
  g_page->base.set_visible(&g_page->base, 0);
  g_shown = 0;
  g_page->base.base.add_ref(&g_page->base.base);
  g_stage->add_child_view(g_stage, &g_page->base); /* creates the Chrome Browser */
  layout_stage(0, 0, 0, 0);
  cef_browser_t* browser = g_page->get_browser(g_page);
  NSLog(@"[gormlin inwindow probe] attached window_style=%d page_style=%d browser=%d",
        (int)window->get_runtime_style(window), (int)g_page->get_runtime_style(g_page),
        browser ? browser->get_identifier(browser) : 0);
  if (browser) browser->base.release(&browser->base);
  return 1;
}

void shim_mac_inwindow_probe_raise(cef_window_t* window) {
  if (!g_stage || !window) return;
  g_stage->base.base.add_ref(&g_stage->base.base);
  window->base.reorder_child_view(&window->base, &g_stage->base, -1);
  int count = window->base.get_child_view_count(&window->base);
  NSLog(@"[gormlin inwindow probe] raised children=%d", count);
}

int shim_mac_inwindow_probe_take(int handle, int x, int y, int w, int h, int want) {
  if (!g_stage || !g_page || !g_window) return 0;
  if (!want) {
    if (handle == g_owner) { g_owner = 0; show_page(0, "tab_hidden"); }
    return 1;
  }
  NSView* sv = (NSView*)g_window->get_window_handle(g_window);
  int width = sv ? (int)NSWidth([sv bounds]) : 0;
  int height = sv ? (int)NSHeight([sv bounds]) : 0;
  if (width <= 0 || height <= 0 || w <= 0 || h <= 0) return 1;
  static int last[7];
  int now[7] = {handle, x, y, w, h, width, height};
  if (g_shown == 1 && memcmp(last, now, sizeof(now)) == 0) return 1;
  memcpy(last, now, sizeof(now));
  int right = width - x - w, bottom = height - y - h;
  g_owner = handle;
  layout_stage(x > 0 ? x : 0, y > 0 ? y : 0, right > 0 ? right : 0,
               bottom > 0 ? bottom : 0);
  NSLog(@"[gormlin inwindow probe] stage owner=%d rect=%d,%d %dx%d window=%dx%d",
        handle, x, y, w, h, width, height);
  show_page(1, "tab_visible");
  return 1;
}
