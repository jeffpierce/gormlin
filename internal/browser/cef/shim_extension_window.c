//go:build windows || darwin || linux
#include "shim_views_private.h"
#include "shim_extension_window.h"
#include "shim_download.h"
#include "shim_native_probe.h"
#if defined(_WIN32)
#include "shim_extension_window_win.h"
extern void goCefExtensionWindowGuardFailed(int, int, unsigned long);
#endif

int shim_extension_same_window(cef_window_handle_t, cef_window_handle_t);
int shim_extension_native_visibility(cef_window_handle_t, cef_window_handle_t, int);
extern int goCefExtensionWindowCreated(unsigned long long, int, int);
extern void goCefExtensionPrivateWindowHidden(int, int);
extern void goCefExtensionWindowSkipped(int, int, int, int);
extern void goCefExtensionDefaultClientClosing(void);
typedef struct extension_window {
  struct extension_window* next;
  uint64_t key;
  ULONGLONG created_at, hidden_at;
  cef_window_t* window;
  cef_window_handle_t native;
  int committed, private_tab;
#if defined(_WIN32)
  int guard_attempted;
  shim_extension_win_guard_t* guard;
#endif
} extension_window_t;

static extension_window_t* windows;
static cef_life_span_handler_t* lifespan;
static cef_display_handler_t* display;
static cef_download_handler_t* download;
static extension_window_t* find_window(uint64_t key) {
  for (extension_window_t* w = windows; w; w = w->next)
    if (w->key == key) return w;
  return NULL;
}
static void forget_window(extension_window_t* w) {
  extension_window_t** at = &windows;
  while (*at != w) at = &(*at)->next;
  *at = w->next;
  if (w->window) w->window->base.base.base.release(&w->window->base.base.base);
#if defined(_WIN32)
  shim_extension_win_guard_release(w->guard);
#endif
  if (w->private_tab) shim_private_context_prune(SHIM_CONTEXT_PRIVATE);
  free(w);
}
static cef_window_handle_t browser_window(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  cef_window_handle_t native = host ? host->get_window_handle(host) : 0;
  if (host) host->base.release(&host->base);
  return native;
}
static int separate_window(cef_window_handle_t native, cef_window_handle_t shell,
                           cef_browser_t* browser) {
  if (!native || shim_extension_same_window(native, shell)) return 0;
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
    if (e->browser && e->browser != browser &&
        (e->kind != SHIM_CONTEXT_NATIVE_CHROME || !find_window(e->token)) &&
        shim_extension_same_window(native, browser_window(e->browser))) return 0;
  }
  return 1;
}
static int hide_window(extension_window_t* w, cef_browser_t* browser) {
  if (!g_window) return 0;
  cef_window_handle_t shell = g_window->get_window_handle(g_window);
  if (!shell) return 0;
  cef_window_handle_t native = browser_window(browser);
  if (!separate_window(native, shell, browser)) return 0;
#if defined(_WIN32)
  if (!w->guard_attempted) {
    w->guard_attempted = 1;
    int id = browser->get_identifier(browser);
    w->guard = shim_extension_win_guard_arm(native, id);
    if (!w->guard) goCefExtensionWindowGuardFailed(id, SHIM_EXTENSION_GUARD_ARM, GetLastError());
  }
#endif
  if (!w->window) {
    browser->base.add_ref(&browser->base);
    cef_browser_view_t* view = p_cef_browser_view_get_for_browser(browser);
    if (view) {
      cef_window_t* window = view->base.get_window(&view->base);
      view->base.base.release(&view->base.base);
      if (window && (window == g_window || window->get_window_handle(window) == shell)) {
        window->base.base.base.release(&window->base.base.base);
        return 0;
      }
      w->window = window;
    }
  }
  if (w->window) {
    w->window->hide(w->window);
    if (w->window->base.base.is_visible(&w->window->base.base)) return 0;
  } else {
    if (w->native && w->native != native) return 0;
    if (!shim_extension_native_visibility(native, shell, 0)) return 0;
    w->native = native;
  }
  if (!w->hidden_at) {
    w->hidden_at = GetTickCount64();
    if (w->private_tab) goCefExtensionPrivateWindowHidden(
        browser->get_identifier(browser), (int)(w->hidden_at - w->created_at));
  }
  return 1;
}
static int restore_window(extension_window_t* w, cef_browser_t* browser) {
  cef_window_handle_t native = browser_window(browser);
  int guarded = 0;
#if defined(_WIN32)
  guarded = shim_extension_win_guard_allow_show(w->guard, native);
#endif
  if (!w->hidden_at && !guarded) return SHIM_EXTENSION_UNTOUCHED;
  cef_window_t* window = w->window;
  if (w->hidden_at && window && !window->is_closed(window)) {
    window->base.base.base.add_ref(&window->base.base.base);
    window->show(window);
    int visible = window->base.base.is_visible(&window->base.base);
    window->base.base.base.release(&window->base.base.base);
    return visible ? SHIM_EXTENSION_READY : SHIM_EXTENSION_RESTORE_FAILED;
  }
  cef_window_handle_t shell = g_window ? g_window->get_window_handle(g_window) : 0;
  int ready = w->hidden_at ? SHIM_EXTENSION_READY : SHIM_EXTENSION_REVEALED_AFTER_HIDE_FAILURE;
  return (guarded || (w->native && w->native == native)) &&
      separate_window(native, shell, browser) && shim_extension_native_visibility(native, shell, 1)
      ? ready : SHIM_EXTENSION_RESTORE_FAILED;
}
static int close_extension_browser(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return SHIM_EXTENSION_CLOSE_FAILED;
  host->close_browser(host, 1);
  host->base.release(&host->base);
  return SHIM_EXTENSION_READY;
}
static void CEF_CALLBACK after_created(cef_life_span_handler_t* self,
                                      cef_browser_t* browser) {
  (void)self;
  shim_lifecycle_callbacks++;
  ULONGLONG created_at = GetTickCount64();
  native_probe("default-create", browser, 0, NULL);
  int id = browser->get_identifier(browser);
  int kind = shim_extension_source_context_kind(browser);
  int adoptable = kind == SHIM_CONTEXT_CONTENT || kind == SHIM_CONTEXT_PRIVATE;
  uint64_t profile = kind == SHIM_CONTEXT_SECURE ? shim_lifecycle_secure_generation() : 0;
  shim_lifecycle_browser_t* owner = shim_lifecycle_reserve_native(SHIM_CONTEXT_NATIVE_CHROME, profile, -1);
  if (owner) shim_lifecycle_created(owner, browser);
  int private_tab = kind == SHIM_CONTEXT_PRIVATE;
  int skipped = !owner ? SHIM_EXTENSION_WINDOW_UNAVAILABLE :
      !adoptable ? SHIM_EXTENSION_PROFILE_MISMATCH :
      !shim_lifecycle_admits_creation() ? SHIM_EXTENSION_HOST_CLOSING : 0;
  if (!skipped) {
    extension_window_t* w = calloc(1, sizeof(*w));
    if (!w) skipped = SHIM_EXTENSION_WINDOW_UNAVAILABLE;
    else if (!goCefExtensionWindowCreated(owner->token, id, private_tab)) {
      skipped = SHIM_EXTENSION_SHELL_UNAVAILABLE;
      free(w);
    } else {
      w->key = owner->token;
      w->created_at = created_at;
      w->private_tab = private_tab;
      w->next = windows;
      windows = w;
      hide_window(w, browser);
    }
  }
  if (skipped) {
    int closing = private_tab && close_extension_browser(browser) == SHIM_EXTENSION_READY;
    goCefExtensionWindowSkipped(id, skipped, private_tab, closing);
  }
  browser->base.release(&browser->base);
  shim_lifecycle_callbacks--;
  shim_lifecycle_changed();
}

static void CEF_CALLBACK address_change(cef_display_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, const cef_string_t* url) {
  (void)self;
  if (frame->is_main(frame)) native_probe("default-address", browser, 0, url);
  shim_lifecycle_browser_t* owner = shim_lifecycle_find_browser(browser);
  extension_window_t* w = owner ? find_window(owner->token) : NULL;
  if (w && frame->is_main(frame) && url && url->length) w->committed = 1;
  frame->base.release(&frame->base);
  browser->base.release(&browser->base);
}
static void CEF_CALLBACK before_close(cef_life_span_handler_t* self,
                                      cef_browser_t* browser) {
  (void)self;
  native_probe("default-close", browser, 0, NULL);
  shim_lifecycle_callbacks++;
  shim_lifecycle_browser_t* owner = shim_lifecycle_find_browser(browser);
  if (owner) {
    extension_window_t* w = find_window(owner->token);
    if (w) forget_window(w);
    if (owner->window_token && !owner->window_bound)
      shim_lifecycle_window_retire(owner->window_token);
    shim_lifecycle_before_close(browser);
    shim_lifecycle_envelope_released(owner);
  }
  browser->base.release(&browser->base);
  shim_lifecycle_callbacks--;
  shim_lifecycle_changed();
}
static cef_string_userfree_t current_address(cef_browser_t* browser) {
  cef_frame_t* frame = browser->get_main_frame(browser);
  if (!frame) return NULL;
  cef_string_userfree_t url = frame->get_url(frame);
  frame->base.release(&frame->base);
  return url;
}
int shim_extension_window_probe(uint64_t key, unsigned short* out, int capacity,
                                int* length, int* hide_ms) {
  extension_window_t* w = find_window(key);
  shim_lifecycle_browser_t* owner = shim_lifecycle_find(key);
  if (!w || !owner || !owner->browser) return SHIM_EXTENSION_SOURCE_CLOSED;
  if (!shim_lifecycle_admits_creation()) return SHIM_EXTENSION_HOST_CLOSING;
  if (!hide_window(w, owner->browser))
    return SHIM_EXTENSION_WINDOW_UNAVAILABLE;
  cef_string_userfree_t url = current_address(owner->browser);
  if (!url) return SHIM_EXTENSION_WAIT;
  int result = SHIM_EXTENSION_WAIT;
  if (url->length > (size_t)capacity) {
    result = SHIM_EXTENSION_ADDRESS_UNSUPPORTED;
  } else if (url->length && (w->committed ||
             !(url->length == 11 && !memcmp(url->str, u"about:blank", 11 * sizeof(*out))))) {
    *length = (int)url->length;
    memcpy(out, url->str, url->length * sizeof(*out));
    result = SHIM_EXTENSION_READY;
  }
  p_cef_string_userfree_utf16_free(url);
  if (result == SHIM_EXTENSION_READY && w->private_tab && !shim_private_context_prepare())
    return SHIM_EXTENSION_CONTEXT_UNAVAILABLE;
  if (w->hidden_at) {
    shim_lifecycle_bind_browser_window(owner);
    *hide_ms = (int)(w->hidden_at - w->created_at);
  }
  return result;
}

int shim_extension_window_fallback(uint64_t key, int abandon) {
  extension_window_t* w = find_window(key);
  if (!w) return SHIM_EXTENSION_SOURCE_CLOSED;
  shim_lifecycle_browser_t* owner = shim_lifecycle_find(key);
  cef_browser_t* browser = owner ? owner->browser : NULL;
  int result = browser ? SHIM_EXTENSION_UNTOUCHED : SHIM_EXTENSION_SOURCE_CLOSED;
  if (!abandon && browser && w->private_tab) return close_extension_browser(browser);
  if (!abandon && browser) result = restore_window(w, browser);
#if defined(_WIN32)
  else shim_extension_win_guard_allow_show(w->guard, 0);
#endif
  if ((w = find_window(key))) forget_window(w); /* Show can reenter before_close. */
  return result;
}

int shim_extension_window_finish(uint64_t key, const unsigned short* expected, int length,
                                 shim_extension_visibility_t* visibility) {
  extension_window_t* w = find_window(key);
  shim_lifecycle_browser_t* owner = shim_lifecycle_find(key);
  if (!w || !owner || !owner->browser) return SHIM_EXTENSION_SOURCE_CLOSED;
  if (!shim_lifecycle_admits_creation()) return SHIM_EXTENSION_HOST_CLOSING;
  cef_string_userfree_t url = current_address(owner->browser);
  int same = url && url->length == (size_t)length &&
      !memcmp(url->str, expected, (size_t)length * sizeof(*expected));
  if (url) p_cef_string_userfree_utf16_free(url);
  if (!same) return SHIM_EXTENSION_SOURCE_CHANGED;
  if (!hide_window(w, owner->browser)) return SHIM_EXTENSION_WINDOW_UNAVAILABLE;
#if defined(_WIN32)
  shim_extension_win_guard_read(w->guard, visibility);
#else
  (void)visibility;
#endif
  /* The replacement is settled before force-closing the old WebContents. */
  return close_extension_browser(owner->browser);
}
static cef_life_span_handler_t* CEF_CALLBACK get_lifespan(cef_client_t* client) {
  (void)client;
  lifespan->base.add_ref(&lifespan->base);
  return lifespan;
}
static cef_display_handler_t* CEF_CALLBACK get_display(cef_client_t* client) {
  (void)client;
  display->base.add_ref(&display->base);
  return display;
}

static cef_download_handler_t* CEF_CALLBACK get_download(cef_client_t* client) {
  (void)client;
  download->base.add_ref(&download->base);
  return download;
}

cef_client_t* CEF_CALLBACK shim_extension_default_client(cef_browser_process_handler_t* self) {
  (void)self;
  static cef_client_t* client;
  if (shim_lifecycle_phase != SHIM_LIFE_RUNNING) goCefExtensionDefaultClientClosing();
  if (!client) {
    client = (cef_client_t*)shim_rc_new(sizeof(*client));
    lifespan = (cef_life_span_handler_t*)shim_rc_new(sizeof(*lifespan));
    display = (cef_display_handler_t*)shim_rc_new(sizeof(*display));
    download = (cef_download_handler_t*)shim_rc_new(sizeof(*download));
    shim_download_install_gate(download);
    shim_download_install_save_page_gate(client);
    client->get_life_span_handler = get_lifespan;
    client->get_display_handler = get_display;
    client->get_download_handler = get_download;
    lifespan->on_after_created = after_created;
    lifespan->on_before_close = before_close;
    display->on_address_change = address_change;
  }
  client->base.add_ref(&client->base);
  return client;
}
