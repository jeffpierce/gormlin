//go:build windows || darwin || linux

#include "shim_internal.h"

/*
 * Web-page popups (window.open, target=_blank). They open as real popup
 * windows that keep window.opener, because SSO sign-in flows (Google and
 * others) message the opener and break when the popup is a Gormlin tab.
 * on_before_popup returns 0 with no_javascript_access untouched, so CEF
 * creates the default popup window in the opener's request context.
 *
 * Each popup is tracked against its opener so Go can show it and so closing
 * the opener tab closes it. Popups are not in the slot table: their events
 * carry the opener's tab handle and the popup's native browser id.
 */

#define POPUP_MAX 16

typedef struct {
  int browser_id, opener_browser_id, opener_handle;
  cef_browser_t* browser; /* owned ref, released when the popup closes */
} popup_t;

static popup_t g_popups[POPUP_MAX];

static popup_t* popup_find(int browser_id) {
  if (browser_id < 0) return NULL;
  for (int i = 0; i < POPUP_MAX; i++)
    if (g_popups[i].browser != NULL && g_popups[i].browser_id == browser_id)
      return &g_popups[i];
  return NULL;
}

static int popup_count(void) {
  int n = 0;
  for (int i = 0; i < POPUP_MAX; i++)
    if (g_popups[i].browser != NULL) n++;
  return n;
}

/* Tab handle that owns this browser as a popup (through any chain), else 0. */
int shim_popup_opener_handle(int browser_id) {
  popup_t* p = popup_find(browser_id);
  return p != NULL ? p->opener_handle : 0;
}

static int opener_tab_handle(int opener_browser_id) {
  int h = shim_table_find_by_browser_id(opener_browser_id);
  return h != 0 ? h : shim_popup_opener_handle(opener_browser_id);
}

static int CEF_CALLBACK on_before_popup(
    cef_life_span_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    int popup_id, const cef_string_t* target_url,
    const cef_string_t* target_frame_name,
    cef_window_open_disposition_t target_disposition, int user_gesture,
    const cef_popup_features_t* features, cef_window_info_t* window_info,
    cef_client_t** client, cef_browser_settings_t* settings,
    cef_dictionary_value_t** extra_info, int* no_javascript_access) {
  int opener = browser != NULL ? browser->get_identifier(browser) : -1;
  int handle = opener_tab_handle(opener);
  (void)self; (void)frame; (void)target_frame_name; (void)features;
  (void)window_info; (void)client; (void)settings; (void)extra_info;
  (void)no_javascript_access;
  /* aux packs the popup id (low 24 bits), gesture and disposition for the receipt. */
  int aux = (popup_id & 0xffffff) | ((user_gesture ? 1 : 0) << 24) |
            (((int)target_disposition & 0x3f) << 25);
  if (popup_count() >= POPUP_MAX) {
    shim_emit_event(handle, SHIM_EV_POPUP_REFUSED, target_url, popup_count());
    return 1;
  }
  shim_emit_event(handle, SHIM_EV_POPUP_REQUESTED, target_url, aux);
  return 0;
}

static void CEF_CALLBACK on_before_popup_aborted(
    cef_life_span_handler_t* self, cef_browser_t* browser, int popup_id) {
  int opener = browser != NULL ? browser->get_identifier(browser) : -1;
  (void)self;
  shim_emit_event(opener_tab_handle(opener), SHIM_EV_POPUP_ABORTED, NULL, popup_id);
}

void shim_popup_install(cef_life_span_handler_t* lifespan) {
  lifespan->on_before_popup = on_before_popup;
  lifespan->on_before_popup_aborted = on_before_popup_aborted;
}

/* Returns 1 when browser is a popup that is now tracked. */
int shim_popup_after_created(cef_browser_t* browser) {
  cef_browser_host_t* host;
  cef_frame_t* frame;
  cef_string_userfree_t url = NULL;
  int id, opener, slot = -1;
  if (browser == NULL || !browser->is_popup(browser)) return 0;
  host = browser->get_host(browser);
  opener = host != NULL ? host->get_opener_identifier(host) : -1;
  if (host != NULL) host->base.release(&host->base);
  id = browser->get_identifier(browser);
  for (int i = 0; i < POPUP_MAX; i++)
    if (g_popups[i].browser == NULL) { slot = i; break; }
  if (slot < 0) return 0; /* unreachable: before_popup refuses at the cap */
  browser->base.add_ref(&browser->base);
  g_popups[slot].browser = browser;
  g_popups[slot].browser_id = id;
  g_popups[slot].opener_browser_id = opener;
  g_popups[slot].opener_handle = opener_tab_handle(opener);
  frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    url = frame->get_url(frame);
    frame->base.release(&frame->base);
  }
  shim_emit_event(g_popups[slot].opener_handle, SHIM_EV_POPUP_OPENED, url, id);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  return 1;
}

/* Closes popups opened by this browser, then forgets it if it is a popup. */
void shim_page_access_browser_closing(cef_browser_t* browser) {
  int id = browser->get_identifier(browser);
  shim_page_permission_browser_closed(id);
  for (int i = 0; i < POPUP_MAX; i++) {
    cef_browser_host_t* host;
    if (g_popups[i].browser == NULL || g_popups[i].opener_browser_id != id) continue;
    host = g_popups[i].browser->get_host(g_popups[i].browser);
    if (host == NULL) continue;
    host->close_browser(host, 1);
    host->base.release(&host->base);
  }
  popup_t* p = popup_find(id);
  if (p == NULL) return;
  shim_emit_event(p->opener_handle, SHIM_EV_POPUP_CLOSED, NULL, id);
  p->browser->base.release(&p->browser->base);
  memset(p, 0, sizeof(*p));
}

void shim_popup_address(cef_browser_t* browser, const cef_string_t* url) {
  popup_t* p = popup_find(browser->get_identifier(browser));
  if (p != NULL) shim_emit_event(p->opener_handle, SHIM_EV_POPUP_ADDRESS, url, p->browser_id);
}

void shim_popup_title(cef_browser_t* browser, const cef_string_t* title) {
  popup_t* p = popup_find(browser->get_identifier(browser));
  if (p != NULL) shim_emit_event(p->opener_handle, SHIM_EV_POPUP_TITLE, title, p->browser_id);
}

int shim_popup_tracked(int browser_id) { return popup_find(browser_id) != NULL; }

/* Shutdown: no popup may outlive the browser process's teardown. */
void shim_popup_close_all(void) {
  for (int i = 0; i < POPUP_MAX; i++) {
    cef_browser_host_t* host;
    if (g_popups[i].browser == NULL) continue;
    host = g_popups[i].browser->get_host(g_popups[i].browser);
    if (host == NULL) continue;
    host->close_browser(host, 1);
    host->base.release(&host->base);
  }
}
