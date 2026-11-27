//go:build windows || darwin || linux

#include "shim_views_private.h"
#include "shim_extension_window.h"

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
} extension_window_t;

static extension_window_t* windows;
static cef_life_span_handler_t* lifespan;
static cef_display_handler_t* display;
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
  if (w->private_tab) shim_private_context_prune(SHIM_CONTEXT_PRIVATE);
  free(w);
}
#if defined(__APPLE__)
int shim_mac_extension_same_window(cef_window_handle_t first, cef_window_handle_t second);
int shim_mac_extension_window_visibility(cef_window_handle_t native,
    cef_window_handle_t shell, int visible);
#endif

static cef_window_handle_t browser_window(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  cef_window_handle_t native = host ? host->get_window_handle(host) : 0;
  if (host) host->base.release(&host->base);
  return native;
}
static int same_window(cef_window_handle_t first, cef_window_handle_t second) {
  if (!first || !second) return 0;
#if defined(_WIN32)
  return GetAncestor(first, GA_ROOT) == GetAncestor(second, GA_ROOT);
#elif defined(__APPLE__)
  return shim_mac_extension_same_window(first, second);
#else
  return first == second;
#endif
}

static int separate_window(cef_window_handle_t native, cef_window_handle_t shell,
                           cef_browser_t* browser) {
  if (!native || same_window(native, shell)) return 0;
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
    if (e->browser && e->browser != browser &&
        (e->kind != SHIM_CONTEXT_NATIVE_CHROME || !find_window(e->token)) &&
        same_window(native, browser_window(e->browser))) return 0;
  }
  return 1;
}
static int native_visibility(cef_window_handle_t native,
    cef_window_handle_t shell, int visible) {
  if (!native || native == shell) return 0;
#if defined(_WIN32)
  HWND root = GetAncestor(native, GA_ROOT);
  if (!root || root == GetAncestor(shell, GA_ROOT)) return 0;
  ShowWindow(root, visible ? SW_SHOWNOACTIVATE : SW_HIDE);
  return !!IsWindowVisible(root) == visible;
#elif defined(__APPLE__)
  return shim_mac_extension_window_visibility(native, shell, visible);
#elif defined(__linux__)
  Display* x11 = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
  XWindowAttributes attributes;
  if (!x11 || !XGetWindowAttributes(x11, native, &attributes)) return 0;
  if (visible) XMapWindow(x11, native);
  else XUnmapWindow(x11, native);
  return XGetWindowAttributes(x11, native, &attributes) &&
      (attributes.map_state != IsUnmapped) == visible;
#endif
}

static int hide_window(extension_window_t* w, cef_browser_t* browser) {
  if (!g_window) return 0;
  cef_window_handle_t shell = g_window->get_window_handle(g_window);
  if (!shell) return 0;
  cef_window_handle_t native = browser_window(browser);
  if (!separate_window(native, shell, browser)) return 0;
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
    if (!native_visibility(native, shell, 0)) return 0;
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
  if (!w->hidden_at) return SHIM_EXTENSION_UNTOUCHED;
  if (w->window && !w->window->is_closed(w->window)) {
    w->window->show(w->window);
    return w->window->base.base.is_visible(&w->window->base.base)
        ? SHIM_EXTENSION_READY : SHIM_EXTENSION_RESTORE_FAILED;
  }
  cef_window_handle_t native = browser_window(browser);
  cef_window_handle_t shell = g_window ? g_window->get_window_handle(g_window) : 0;
  return w->native && w->native == native && native_visibility(native, shell, 1)
      ? SHIM_EXTENSION_READY : SHIM_EXTENSION_RESTORE_FAILED;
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
  shim_lifecycle_browser_t* owner = shim_lifecycle_find_browser(browser);
  extension_window_t* w = owner ? find_window(owner->token) : NULL;
  if (w && frame->is_main(frame) && url && url->length) w->committed = 1;
  frame->base.release(&frame->base);
  browser->base.release(&browser->base);
}
static void CEF_CALLBACK before_close(cef_life_span_handler_t* self,
                                      cef_browser_t* browser) {
  (void)self;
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

int shim_extension_window_finish(uint64_t key, const unsigned short* expected, int length) {
  extension_window_t* w = find_window(key);
  shim_lifecycle_browser_t* owner = shim_lifecycle_find(key);
  if (!w || !owner || !owner->browser) return SHIM_EXTENSION_SOURCE_CLOSED;
  if (!expected) {
    if (w->private_tab) return close_extension_browser(owner->browser);
    int result = restore_window(w, owner->browser);
    forget_window(w);
    return result;
  }
  if (!shim_lifecycle_admits_creation()) return SHIM_EXTENSION_HOST_CLOSING;
  cef_string_userfree_t url = current_address(owner->browser);
  int same = url && url->length == (size_t)length &&
      !memcmp(url->str, expected, (size_t)length * sizeof(*expected));
  if (url) p_cef_string_userfree_utf16_free(url);
  if (!same) return SHIM_EXTENSION_SOURCE_CHANGED;
  if (!hide_window(w, owner->browser)) return SHIM_EXTENSION_WINDOW_UNAVAILABLE;
  /* Cloning loses the returned tab ID, opener, POST body and sessionStorage.
   * The replacement is settled before force-closing the old WebContents. */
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

cef_client_t* CEF_CALLBACK shim_extension_default_client(cef_browser_process_handler_t* self) {
  (void)self;
  static cef_client_t* client;
  if (shim_lifecycle_phase != SHIM_LIFE_RUNNING) goCefExtensionDefaultClientClosing();
  if (!client) {
    client = (cef_client_t*)shim_rc_new(sizeof(*client));
    lifespan = (cef_life_span_handler_t*)shim_rc_new(sizeof(*lifespan));
    display = (cef_display_handler_t*)shim_rc_new(sizeof(*display));
    client->get_life_span_handler = get_lifespan;
    client->get_display_handler = get_display;
    lifespan->on_after_created = after_created;
    lifespan->on_before_close = before_close;
    display->on_address_change = address_change;
  }
  client->base.add_ref(&client->base);
  return client;
}
