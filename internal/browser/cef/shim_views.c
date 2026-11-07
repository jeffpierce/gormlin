//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_views_private.h"
#if defined(__APPLE__)
#include "shim_presentation_mac.h"
#endif
#include "include/capi/views/cef_fill_layout_capi.h"

cef_window_t* g_window;
int g_shell_handle;
static int g_x, g_y, g_width, g_height;

static void CEF_CALLBACK view_browser_created(
    cef_browser_view_delegate_t* self, cef_browser_view_t* view,
    cef_browser_t* browser) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  int handle = delegate->handle;
  shim_slot_t* slot = shim_slot_get(handle);
  (void)view;
  if (browser == NULL || !slot || slot->retiring || slot->browser != NULL) return;
  browser->base.add_ref(&browser->base);
  slot->browser = browser;
  slot->browser_id = browser->get_identifier(browser);
  int browser_id = slot->browser_id;
  shim_emit_event(handle, SHIM_EV_CREATED, NULL, browser_id);
}

static cef_rect_t CEF_CALLBACK initial_bounds(cef_window_delegate_t* self,
                                               cef_window_t* window) {
  cef_rect_t r = {g_x, g_y, g_width, g_height};
  (void)self; (void)window;
  shim_views_clamp_initial_bounds(&r);
  return r;
}

/* The smallest window the UI is laid out for: at 480 DIP wide every control
 * still fits (frontend narrow-window collapse rules), and the height keeps the
 * header, a screen's content and the composer usable. Views enforces it on all
 * three platforms (WM_GETMINMAXINFO, NSWindow contentMinSize, X11 size hints). */
#define SHIM_VIEWS_MIN_WIDTH 480
#define SHIM_VIEWS_MIN_HEIGHT 480

static cef_size_t CEF_CALLBACK minimum_size(cef_view_delegate_t* self,
                                             cef_view_t* view) {
  cef_size_t s = {SHIM_VIEWS_MIN_WIDTH, SHIM_VIEWS_MIN_HEIGHT};
  (void)self; (void)view;
  return s;
}

static cef_runtime_style_t CEF_CALLBACK window_runtime_style(
    cef_window_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_ALLOY;
}

static cef_runtime_style_t CEF_CALLBACK browser_view_runtime_style(
    cef_browser_view_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_ALLOY;
}

static int CEF_CALLBACK frameless(cef_window_delegate_t* self,
                                   cef_window_t* window) {
  (void)self; (void)window;
#if defined(__APPLE__)
  return 0; /* AppKit owns the native titlebar and window controls. */
#else
  return 1;
#endif
}
static int CEF_CALLBACK can_resize(cef_window_delegate_t* self,
                                    cef_window_t* window) {
  (void)self; (void)window;
  return 1;
}
static int CEF_CALLBACK can_maximize(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  return 1;
}
static int CEF_CALLBACK can_minimize(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  return 1;
}

static int CEF_CALLBACK can_close(cef_window_delegate_t* self, cef_window_t* window) {
  (void)self; (void)window;
  return shim_views_can_close();
}

static void CEF_CALLBACK window_bounds_changed(
    cef_window_delegate_t* self, cef_window_t* window,
    const cef_rect_t* new_bounds) {
  (void)self;
#if defined(_WIN32)
  extern void goCefModalBounds(int, int, int, int);
  if (new_bounds != NULL) goCefModalBounds(new_bounds->x, new_bounds->y,
      new_bounds->width, new_bounds->height);
#endif
  if (window != NULL && new_bounds != NULL) {
    goCefWindowBoundsChanged(new_bounds->x, new_bounds->y,
        new_bounds->width, new_bounds->height, window->is_maximized(window),
        window->is_minimized(window));
  }
  /* FillLayout resizes the shell; content overlays retain their explicit DIP
   * bounds until the shell's next stage.rect event. */
  if (window != NULL) window->base.layout(&window->base);
}

static void CEF_CALLBACK window_destroyed(cef_window_delegate_t* self,
                                           cef_window_t* window) {
  cef_window_t* owned = g_window;
  (void)self;
  (void)window;
#if defined(__APPLE__)
  shim_mac_live_resize_window_destroyed();
#endif
  if (owned != NULL) {
    g_window = NULL;
    goCefWindowDestroyed();
    owned->base.base.base.release(&owned->base.base.base);
  }
}

static int create_view(int kind, int x, int y, int w, int h,
                       const unsigned short* url, int url_len) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  cef_browser_view_t* view;
  cef_overlay_controller_t* overlay;
  cef_browser_settings_t settings;
  cef_string_t target;
  cef_dictionary_value_t* extra;
  cef_rect_t bounds = {x, y, w, h};
  cef_client_t* client;
  shim_browser_view_delegate_t* delegate;
  int handle;
  shim_creation_begin();
  if (g_window == NULL || context == NULL || w <= 0 || h <= 0)
    return shim_creation_fail("browser_view_invalid_setup");
  handle = shim_table_alloc();
  if (handle == 0) return 0;
  shim_slot_get(handle)->context_kind = kind;
  extra = shim_webmcp_extra_or_fail(kind, handle);
  if (extra == NULL) return 0;
  shim_client_init();
  client = shim_client();
  /* CEF validates the public ABI size; the handle stays private. */
  delegate = (shim_browser_view_delegate_t*)shim_nav_rc_new(
      sizeof(cef_browser_view_delegate_t), sizeof(*delegate));
  if (delegate == NULL) {
    shim_table_free(handle);
    return shim_creation_fail("browser_view_delegate_allocation_failed");
  }
  delegate->handle = handle;
  delegate->api.on_browser_created = view_browser_created;
  delegate->api.get_browser_runtime_style = browser_view_runtime_style;
  shim_focus_trace_install_view_delegate(&delegate->api);
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  shim_set_str(&target, url, url_len);
  client->base.add_ref(&client->base);
  context->base.base.add_ref(&context->base.base);
  view = p_cef_browser_view_create(client, &target, &settings, extra,
                                   context, &delegate->api);
  if (view == NULL) {
    shim_table_free(handle);
    return shim_creation_fail("browser_view_create_failed");
  }
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring) {
    view->base.base.release(&view->base.base);
    return shim_creation_fail("browser_view_lifetime_retired_during_create");
  }
  slot->view = view;
  /* Shell controls need Views focus as well as renderer focus. */
  if (kind == SHIM_CONTEXT_SHELL) {
    view->base.set_focusable(&view->base, 1);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->view != view)
      return shim_creation_fail("browser_view_retired_during_focus_setup");
  }
  if (kind == SHIM_CONTEXT_SHELL) {
    view->base.base.add_ref(&view->base.base);
    g_window->base.add_child_view(&g_window->base, &view->base);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->view != view)
      return shim_creation_fail("browser_view_retired_during_child_attach");
  } else {
    /* A custom overlay owns absolute bounds; set_bounds alone cannot move Views. */
    view->base.base.add_ref(&view->base.base);
    overlay = g_window->add_overlay_view(g_window, &view->base,
                                         CEF_DOCKING_MODE_CUSTOM, 1);
    if (overlay == NULL) {
      slot = shim_slot_get(handle);
      if (!slot || slot->retiring) {
        return shim_creation_fail("browser_view_overlay_create_failed");
      }
      int browser_alive = slot->browser != NULL;
      slot->view = NULL;
      /* CEF Unwrap consumed the call ref; only the detached slot ref remains. */
      view->base.base.release(&view->base.base);
      if (browser_alive) shim_views_request_close(handle);
      else shim_table_free(handle);
      return shim_creation_fail("browser_view_overlay_create_failed");
    }
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring) {
      if (overlay->is_valid(overlay)) overlay->destroy(overlay);
      overlay->base.release(&overlay->base);
      return shim_creation_fail("browser_view_lifetime_retired_during_overlay_create");
    }
    slot->overlay = overlay;
    overlay->set_bounds(overlay, &bounds);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->overlay != overlay)
      return shim_creation_fail("browser_view_retired_during_bounds_setup");
    /* Keep the browser hidden until stage.rect makes this tab visible. */
    overlay->set_visible(overlay, 0);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->overlay != overlay)
      return shim_creation_fail("browser_view_retired_during_visibility_setup");
  }
  return handle;
}
int shim_create_shell_window(int x, int y, int width, int height,
                             const unsigned short* title, int title_len,
                             const unsigned short* url, int url_len,
                             const unsigned char* icon, int icon_len) {
  cef_window_delegate_t* delegate;
  cef_fill_layout_t* layout;
  cef_size_t size;
  int handle;
  cef_string_t native_title = {0};
  shim_creation_begin();
  if (g_window != NULL || width <= 0 || height <= 0 ||
      p_cef_window_create_top_level == NULL)
    return shim_creation_fail("shell_window_invalid_setup");
#if defined(__APPLE__)
  shim_mac_views_reset_close();
#endif
    /* Register before the top-level exists. */
#if defined(_WIN32)
  if (!shim_taskbar_register())
    return shim_creation_fail("shell_taskbar_registration_failed");
#else
  (void)icon; (void)icon_len;
#endif
  g_x = x;
  g_y = y;
  g_width = width;
  g_height = height;
  delegate = (cef_window_delegate_t*)shim_rc_new(sizeof(*delegate));
  if (delegate == NULL)
    return shim_creation_fail("shell_window_delegate_allocation_failed");
  delegate->get_initial_bounds = initial_bounds;
  delegate->get_window_runtime_style = window_runtime_style;
  delegate->is_frameless = frameless;
  delegate->base.base.get_minimum_size = minimum_size;
#if defined(__APPLE__)
  shim_mac_views_install_window_callbacks(delegate);
#endif
  delegate->can_resize = can_resize;
  delegate->can_maximize = can_maximize;
  delegate->can_minimize = can_minimize;
  delegate->can_close = can_close;
  delegate->on_window_activation_changed = shim_views_window_activation_changed;
  delegate->on_window_bounds_changed = window_bounds_changed;
  delegate->on_window_destroyed = window_destroyed;
  delegate->on_key_event = shim_focus_trace_window_key_fallback;
  g_window = p_cef_window_create_top_level(delegate);
  if (g_window == NULL)
    return shim_creation_fail("shell_window_create_failed");
  shim_set_str(&native_title, title, title_len);
  g_window->set_title(g_window, &native_title);
#if defined(_WIN32)
  if (icon_len <= 0 || !shim_views_apply_icons(g_window, icon, icon_len)) {
    g_window->close(g_window);
    return shim_creation_fail("shell_window_icon_setup_failed");
  }
#endif
  layout = g_window->base.set_to_fill_layout(&g_window->base);
  if (layout == NULL) {
    g_window->close(g_window);
    return shim_creation_fail("shell_window_fill_layout_failed");
  }
  layout->base.base.release(&layout->base.base);
#if defined(_WIN32)
  if (!shim_taskbar_watch()) {
    g_window->close(g_window);
    return shim_creation_fail("shell_taskbar_watch_failed");
  }
#endif
  handle = create_view(SHIM_CONTEXT_SHELL, 0, 0, width, height, url, url_len);
  if (handle == 0) {
    g_window->close(g_window);
    const char* cause = shim_creation_error();
    return shim_creation_fail(cause);
  }
  g_shell_handle = handle;
  size.width = width;
  size.height = height;
  g_window->center_window(g_window, &size);
  g_window->show(g_window);
  /* Activate for physical keyboard input on launch. */
  g_window->activate(g_window);
  return handle;
}
int shim_create_content_view(int x, int y, int w, int h,
                              const unsigned short* url, int url_len) {
#if defined(__APPLE__)
  return shim_mac_content_create(x, y, w, h, url, url_len, SHIM_CONTEXT_CONTENT);
#else
  return create_view(SHIM_CONTEXT_CONTENT, x, y, w, h, url, url_len);
#endif
}
