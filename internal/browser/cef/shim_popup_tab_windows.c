//go:build windows

#include "shim_internal.h"

/* CEF's original popup becomes a Chrome child of the shell, keeping window.opener. */

extern void goCefPopupTabAdopted(int handle, int opener_handle, int browser_id, int popup_id,
    int routing, int matched_by, unsigned short* url, int url_len);

#define TAB_PENDING_MAX 16
enum { TAB_SHELL_GONE = 1, TAB_TABLE_FULL = 2, TAB_EXTRA_UNAVAILABLE = 3, TAB_SLOT_FAILED = 4,
       TAB_ABORTED = 5, TAB_OPENER_CLOSED = 7,
       TAB_ADOPTION_FAILED = 8 };
enum { MATCH_SHELL_CHILD = 1 };

typedef struct {
  int handle, opener_id, opener_handle, popup_id, routing; /* handle 0: free */
} pending_tab_t;

static pending_tab_t g_tabs[TAB_PENDING_MAX];

static HWND shell_window(void) {
  HWND shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  return shell != NULL && IsWindow(shell) ? shell : NULL;
}

static HWND browser_window(cef_browser_t* browser) {
  cef_browser_host_t* host = browser != NULL ? browser->get_host(browser) : NULL;
  HWND hwnd;
  if (host == NULL) return NULL;
  hwnd = (HWND)host->get_window_handle(host);
  host->base.release(&host->base);
  return hwnd;
}

static int shell_child(HWND hwnd, HWND shell) {
  return shell && hwnd && (GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_CHILD) &&
      GetAncestor(hwnd, GA_PARENT) == shell;
}

static int refuse(int opener_handle, int popup_id, int routing, int cause, const char* detail) {
  goCefPopupTabFailed(0, opener_handle, popup_id, routing, cause, (char*)detail);
  return 0;
}

int shim_popup_tab_prepare(int opener_handle, int opener_id, int popup_id, int routing,
                           cef_window_info_t* wi, cef_dictionary_value_t** extra_info) {
  HWND shell = shell_window(), opener = browser_window(shim_table_get(opener_handle));
  pending_tab_t* p = NULL;
  cef_dictionary_value_t* extra;
  int handle, kind = shim_popup_opener_kind(opener_handle);
  for (int i = 0; i < TAB_PENDING_MAX && p == NULL; i++)
    if (g_tabs[i].handle == 0) p = &g_tabs[i];
  if (!wi || !shell_child(opener, shell))
    return refuse(opener_handle, popup_id, routing, TAB_SHELL_GONE, "opener_is_not_a_shell_child");
  if (p == NULL) return refuse(opener_handle, popup_id, routing, TAB_TABLE_FULL, "");
  /* As every tab of its kind: a secure popup gets no WebMCP polyfill. */
  extra = extra_info != NULL && shim_kind_is_host_readable(kind)
              ? shim_webmcp_extra_info(WEBMCP_KIND_PAGE) : NULL;
  if (extra == NULL && (extra_info == NULL || kind != SHIM_CONTEXT_SECURE))
    return refuse(opener_handle, popup_id, routing, TAB_EXTRA_UNAVAILABLE, "");
  handle = shim_table_alloc();
  if (handle == 0) {
    if (extra != NULL) extra->base.release(&extra->base);
    return refuse(opener_handle, popup_id, routing, TAB_SLOT_FAILED, shim_creation_error());
  }
  shim_slot_get(handle)->context_kind = kind;
  if (*extra_info != NULL) (*extra_info)->base.release(&(*extra_info)->base);
  *extra_info = extra; /* CEF takes this reference; NULL for a secure popup */
  memset(p, 0, sizeof(*p));
  p->handle = handle;
  p->opener_id = opener_id;
  p->opener_handle = opener_handle;
  p->popup_id = popup_id;
  p->routing = routing;
  wi->parent_window = shell;
  wi->style = WS_CHILD | WS_CLIPCHILDREN | WS_CLIPSIBLINGS | WS_TABSTOP;
  wi->ex_style = WS_EX_NOACTIVATE; /* CEF shows it unfocused; Gormlin presents and focuses */
  /* CEF pins externally parented widgets to (0,0) until adoption. Use a
   * nonempty size to avoid CEF's default window bounds, then hide on adoption. */
  wi->bounds = (cef_rect_t){0, 0, 1, 1};
  wi->runtime_style = CEF_RUNTIME_STYLE_CHROME; /* must match the opener */
  return 1;
}

static pending_tab_t* exact_pending(int opener_id, int popup_id) {
  if (popup_id < 0) return NULL;
  for (int i = 0; i < TAB_PENDING_MAX; i++)
    if (g_tabs[i].handle != 0 && g_tabs[i].opener_id == opener_id &&
        g_tabs[i].popup_id == popup_id) return &g_tabs[i];
  return NULL;
}
int shim_popup_tab_reserved(int opener_id,int popup_id){return exact_pending(opener_id,popup_id)!=NULL;}

static void fail_pending_tab(pending_tab_t* p, int cause, const char* detail) {
  pending_tab_t failed;
  shim_slot_t* slot;
  if (p == NULL) return;
  failed = *p;
  memset(p, 0, sizeof(*p));
  slot = shim_slot_get(failed.handle);
  if (slot != NULL && !slot->retiring && slot->browser == NULL)
    shim_table_free(failed.handle);
  goCefPopupTabFailed(failed.handle, failed.opener_handle, failed.popup_id, failed.routing, cause, (char*)detail);
}

/* Returns 1 when the exact tab reservation was adopted or failed closed. A
 * missing exact match is never allowed to consume a different popup request. */
int shim_popup_tab_adopt(cef_browser_t* browser, int opener_id) {
  static unsigned short url[SHIM_POPUP_URL_CAP];
  HWND hwnd = browser_window(browser), shell = shell_window();
  int popup_id = shim_lifecycle_popup_id(browser);
  pending_tab_t* p = exact_pending(opener_id, popup_id);
  if (!p) return 0; /* DevTools and other native families do not use tab reservations. */
  shim_slot_t* slot = shim_slot_get(p->handle);
  int slot_available = slot && !slot->retiring && !slot->browser;
  if (hwnd) ShowWindow(hwnd, SW_HIDE);
  if (!shell_child(hwnd, shell) || !slot_available) {
    HWND root = hwnd ? GetAncestor(hwnd, GA_ROOT) : NULL;
    shim_lifecycle_browser_t* owner = shim_lifecycle_find_browser(browser);
    /* An unprojected child must never send a close notice to the shell. An
     * unexpected window with its own root can be closed by its native owner. */
    if (owner && (!shell || root != shell)) {
      owner->close_on_created = 1;
      if (root && root != hwnd) {
        owner->root_window_token = shim_lifecycle_window_reserve(SHIM_WINDOW_POPUP);
        if (owner->root_window_token) {
          shim_lifecycle_window_profile(owner->root_window_token, owner->profile);
          shim_lifecycle_bind_browser_window(owner);
        } else {
          shim_lifecycle_native_reservation_failed();
        }
      }
    }
    fail_pending_tab(p, TAB_ADOPTION_FAILED, !hwnd ? "popup_widget_unavailable" :
        !slot_available ? "tab_slot_not_available" : "popup_window_not_a_shell_child");
    shim_popup_request_drop(opener_id, popup_id, 0);
    return 1;
  }
  pending_tab_t t = *p;
  memset(p, 0, sizeof(*p));
  int id = browser->get_identifier(browser);
  browser->base.add_ref(&browser->base); /* the slot's owned ref */
  slot->browser = browser;
  slot->browser_id = id;
  shim_lifecycle_adopted(browser, t.handle);
  int n = shim_popup_request_take(opener_id, t.popup_id, url);
  shim_emit_event(t.handle, SHIM_EV_CREATED, NULL, id);
  goCefPopupTabAdopted(t.handle, t.opener_handle, id, t.popup_id, t.routing, MATCH_SHELL_CHILD,
                       n > 0 ? url : NULL, n > 0 ? n : 0);
  return 1;
}

/* Releases reserved tab slots: one popup CEF aborted, or (popup_id < 0) all of
 * a closing opener's, for which CEF reports no abort. */
void shim_popup_tab_abort(int opener_id, int popup_id, const char* cause) {
  for (int i = 0; i < TAB_PENDING_MAX; i++) {
    pending_tab_t* p = &g_tabs[i];
    if (p->handle == 0 || p->opener_id != opener_id || (popup_id >= 0 && p->popup_id != popup_id))
      continue;
    goCefPopupTabFailed(p->handle, p->opener_handle, p->popup_id, p->routing,
                        popup_id >= 0 ? TAB_ABORTED : TAB_OPENER_CLOSED, (char*)cause);
    shim_table_free(p->handle);
    memset(p, 0, sizeof(*p));
  }
}
