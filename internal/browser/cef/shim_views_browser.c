//go:build windows || darwin || linux
#include "shim_views_private.h"
#include "shim_branding.h"
#if defined(__APPLE__)
#include "shim_mac_popup_window.h"
#endif

static void CEF_CALLBACK view_browser_created(
    cef_browser_view_delegate_t* self, cef_browser_view_t* view,
    cef_browser_t* browser) {
  shim_browser_view_delegate_t* delegate = (shim_browser_view_delegate_t*)self;
  int handle = delegate->handle;
  shim_slot_t* slot = shim_slot_get(handle);
  (void)view;
  if (browser == NULL || browser->is_popup(browser) || !slot || slot->retiring || slot->browser != NULL) goto done;
  browser->base.add_ref(&browser->base);
  slot->browser = browser;
  slot->browser_id = browser->get_identifier(browser);
  shim_lifecycle_adopted(browser,handle);
  int browser_id = slot->browser_id;
  shim_emit_event(handle, SHIM_EV_CREATED, NULL, browser_id);
  shim_branding_create(handle);
done:
  if (browser) browser->base.release(&browser->base);
  if (view) view->base.base.release(&view->base.base);
}


static cef_runtime_style_t CEF_CALLBACK browser_view_runtime_style(
    cef_browser_view_delegate_t* self) {
  (void)self;
  return CEF_RUNTIME_STYLE_ALLOY;
}


static int create_view(cef_window_t* window, int kind, int x, int y, int w, int h,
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
    extra->base.release(&extra->base);
    shim_table_free(handle);
    return shim_creation_fail("browser_view_delegate_allocation_failed");
  }
  delegate->handle = handle;
  delegate->api.on_browser_created = view_browser_created;
#if defined(__APPLE__)
  delegate->api.on_popup_browser_view_created = shim_mac_popup_view_created;
#endif
  delegate->api.get_browser_runtime_style = browser_view_runtime_style;
  shim_focus_trace_install_view_delegate(&delegate->api);
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  shim_set_str(&target, url, url_len);
  client=shim_lifecycle_client_for(client,handle,kind);
  if(!client){delegate->api.base.base.release(&delegate->api.base.base);extra->base.release(&extra->base);shim_table_free(handle);return 0;}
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
  view->base.base.add_ref(&view->base.base); /* setup stack across reentrant close */
#define VIEW_RETURN(value) do { view->base.base.release(&view->base.base); return (value); } while (0)
  if (g_window != window) {
    shim_views_request_close(handle);
    VIEW_RETURN(shim_creation_fail("browser_view_shell_retired_during_create"));
  }
  /* Shell controls need Views focus as well as renderer focus. */
  if (kind == SHIM_CONTEXT_SHELL) {
    view->base.set_focusable(&view->base, 1);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->view != view)
      VIEW_RETURN(shim_creation_fail("browser_view_retired_during_focus_setup"));
  }
  if (kind == SHIM_CONTEXT_SHELL) {
    view->base.base.add_ref(&view->base.base);
    window->base.add_child_view(&window->base, &view->base);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->view != view)
      VIEW_RETURN(shim_creation_fail("browser_view_retired_during_child_attach"));
  } else {
    /* A custom overlay owns absolute bounds; set_bounds alone cannot move Views. */
    view->base.base.add_ref(&view->base.base);
    overlay = window->add_overlay_view(window, &view->base,
                                         CEF_DOCKING_MODE_CUSTOM, 1);
    if (overlay == NULL) {
      slot = shim_slot_get(handle);
      if (!slot || slot->retiring) {
        VIEW_RETURN(shim_creation_fail("browser_view_overlay_create_failed"));
      }
      int browser_alive = slot->browser != NULL;
      slot->view = NULL;
      /* CEF Unwrap consumed the call ref; only the detached slot ref remains. */
      view->base.base.release(&view->base.base);
      if (browser_alive) shim_views_request_close(handle);
      else shim_table_free(handle);
      VIEW_RETURN(shim_creation_fail("browser_view_overlay_create_failed"));
    }
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring) {
      if (overlay->is_valid(overlay)) overlay->destroy(overlay);
      overlay->base.release(&overlay->base);
      VIEW_RETURN(shim_creation_fail("browser_view_lifetime_retired_during_overlay_create"));
    }
    slot->overlay = overlay;
    overlay->base.add_ref(&overlay->base); /* setup stack */
    overlay->set_bounds(overlay, &bounds);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->overlay != overlay) {
      overlay->base.release(&overlay->base);
      VIEW_RETURN(shim_creation_fail("browser_view_retired_during_bounds_setup"));
    }
    /* Keep the browser hidden until stage.rect makes this tab visible. */
    overlay->set_visible(overlay, 0);
    overlay->base.release(&overlay->base);
    slot = shim_slot_get(handle);
    if (!slot || slot->retiring || slot->overlay != overlay)
      VIEW_RETURN(shim_creation_fail("browser_view_retired_during_visibility_setup"));
  }
  VIEW_RETURN(handle);
#undef VIEW_RETURN
}

int shim_views_create_view(int kind,int x,int y,int w,int h,
    const unsigned short* url,int url_len) {
  cef_window_t* window = g_window;
  if (!window) return shim_creation_fail("browser_view_shell_unavailable");
  window->base.base.base.add_ref(&window->base.base.base);
  int handle = create_view(window,kind,x,y,w,h,url,url_len);
  window->base.base.base.release(&window->base.base.base);
  return handle;
}
