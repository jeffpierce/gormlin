//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_presentation_trace.h"

/*
 * Web-page popups (window.open, target=_blank), routed by CEF's declared
 * disposition. NEW_FOREGROUND_TAB and NEW_BACKGROUND_TAB from a content tab are
 * created as Gormlin tabs (shim_popup_tab_windows.c); the rest, NEW_POPUP among
 * them, open in a plain Gormlin frame (shim_popup_frame_windows.c). Both keep
 * window.opener, which SSO flows need.
 *
 * Each popup is tracked against its opener so Go can show it and so closing
 * the opener tab closes it. Popups are not in the slot table: their events
 * carry the opener's tab handle and the popup's native browser id.
 */

#define POPUP_MAX 16

typedef shim_popup_projection_t popup_t;

static popup_t* popup_find(int browser_id) {
  if (browser_id < 0) return NULL;
  for (shim_lifecycle_browser_t* e=shim_lifecycle_browsers;e;e=e->next)
    if (e->popup.browser && e->popup.browser_id==browser_id) return &e->popup;
  return NULL;
}

/* Re-find after callbacks: close can synchronously retire another entry. */
static popup_t* popup_next(uint64_t after) {
  shim_lifecycle_browser_t* found=NULL;
  for (shim_lifecycle_browser_t* e=shim_lifecycle_browsers;e;e=e->next)
    if(e->popup.browser && e->token>after && (!found || e->token<found->token))found=e;
  return found?&found->popup:NULL;
}

static int popup_count(void) { return (int)shim_lifecycle_popup_capacity_count(); }

/* Tab handle that owns this browser as a popup (through any chain), else 0. */
int shim_popup_opener_handle(int browser_id) {
  popup_t* p = popup_find(browser_id);
  return p != NULL ? p->opener_handle : 0;
}

/* CEF creates a popup in its opener's request context; a secure tab's popups
 * are therefore secure. Unknown openers read as content, and the Go adoption
 * readback refuses any tab whose actual context differs. */
int shim_popup_opener_kind(int opener_handle) {
  shim_slot_t* slot = opener_handle != 0 ? shim_slot_get(opener_handle) : NULL;
  return slot != NULL && shim_kind_is_page(slot->context_kind) ? slot->context_kind
                                                                : SHIM_CONTEXT_CONTENT;
}

static int opener_tab_handle(int opener_browser_id) {
  int h = shim_table_find_by_browser_id(opener_browser_id);
  return h != 0 ? h : shim_popup_opener_handle(opener_browser_id);
}

/* A windowed page tab, or a popup already in a Gormlin frame: its popups get
 * a frame too. The shell is Views-hosted, where CEF ignores window_info. */
static int frames_popups(int opener_browser_id) {
  int h = shim_table_find_by_browser_id(opener_browser_id);
  shim_slot_t* slot = h != 0 ? shim_slot_get(h) : NULL;
  popup_t* p;
  if (slot != NULL) return shim_kind_is_page(slot->context_kind) && slot->view == NULL;
  p = popup_find(opener_browser_id);
  return p != NULL && p->frame != NULL;
}

static void close_popup(popup_t* p, int force) {
  (void)force; /* Visible popup dismissal always honors matching Stay. */
  shim_lifecycle_browser_t* entry=shim_lifecycle_find_browser(p->browser);
  if(!entry)return;
  int id=p->browser_id; uint64_t key=entry->token;
  int requested=shim_lifecycle_close(entry->token,shim_lifecycle_attempt,0);
  // close_browser can synchronously re-enter Stay or BeforeClose. Never put
  // a latch back onto a cleared/reused popup record after that callback.
  p=popup_find(id);
  entry=shim_lifecycle_find(key);
  if(p && p->key==key && requested>0 && entry && !entry->retired && !entry->declined)p->closing=1;
}
void shim_popup_close_declined(int browser_id) {
 popup_t* p=popup_find(browser_id);if(p)p->closing=0;
}

/* A tab disposition from a page tab, or from a popup a page tab owns. */
static int popup_as_tab(int handle, cef_window_open_disposition_t disposition) {
  shim_slot_t* slot = handle != 0 ? shim_slot_get(handle) : NULL;
  if (!SHIM_POPUP_TABS || !slot || !shim_kind_is_page(slot->context_kind) ||
      shim_ext_is_control(handle)) return 0;
  return slot->context_kind == SHIM_CONTEXT_PRIVATE ||
      disposition == CEF_WOD_NEW_FOREGROUND_TAB || disposition == CEF_WOD_NEW_BACKGROUND_TAB;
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
  int no_js = no_javascript_access != NULL && *no_javascript_access != 0;
  int as_tab = popup_as_tab(handle, target_disposition);
  unsigned int frame_error = 0;
  (void)self; (void)frame; (void)target_frame_name; (void)client;
  /* aux: popup id (20 bits), gesture, no_javascript_access, as_tab, disposition. */
  int aux = (popup_id & 0xfffff) | ((user_gesture ? 1 : 0) << 20) | (no_js << 21) |
            (as_tab << 22) | (((int)target_disposition & 0x3f) << 23);
  /* Another application's link opens no tab or window, whatever the cap:
   * it is offered on the opener's tab like a same-tab link. */
  if (shim_popup_opener_kind(handle) != SHIM_CONTEXT_PRIVATE &&
      shim_app_link_popup_kept(browser, handle, target_url, user_gesture)) return 1;
  if (!as_tab && (popup_count() >= POPUP_MAX || !shim_lifecycle_popup_capacity_reserve_current())) {
    shim_emit_event(handle, SHIM_EV_POPUP_REFUSED, target_url, popup_count());
    return 1;
  }
  shim_emit_event(handle, SHIM_EV_POPUP_REQUESTED, target_url, aux);
  /* A tab is created at the stage; refusals carry their own receipt. */
  if (as_tab && !shim_popup_tab_prepare(handle, opener, popup_id, (int)target_disposition,
                                        window_info, extra_info))
    return 1;
  /* A page's popup gets Gormlin's frame; no frame means no popup, never Chrome's. */
  if (!as_tab && frames_popups(opener) &&
      !shim_popup_frame_prepare(handle, opener, popup_id, features, window_info, &frame_error)) {
    shim_emit_event(handle, SHIM_EV_POPUP_REFUSED, target_url, -(int)(frame_error & 0x7fffffff) - 1);
    return 1;
  }
  shim_popup_request_note(opener, handle, popup_id, target_url);
  if (settings != NULL) settings->background_color = 0xFFFFFFFF; /* web default canvas */
  /* Only a popup adopted as a tab has the address-bar badge; a framed or
   * default popup window keeps Chrome's transient zoom bubble. */
  if (settings != NULL && as_tab) shim_page_no_zoom_bubble(settings);
  return 0;
}

static void CEF_CALLBACK on_before_popup_aborted(
    cef_life_span_handler_t* self, cef_browser_t* browser, int popup_id) {
  int opener = browser != NULL ? browser->get_identifier(browser) : -1;
  (void)self;
  shim_popup_frame_abort(opener, popup_id, 0);
  shim_popup_tab_abort(opener, popup_id);
  shim_popup_request_drop(opener, popup_id, 0);
  shim_emit_event(opener_tab_handle(opener), SHIM_EV_POPUP_ABORTED, NULL, popup_id);
}

void shim_popup_install(cef_life_span_handler_t* lifespan) {
  lifespan->on_before_popup = on_before_popup;
  lifespan->on_before_popup_aborted = on_before_popup_aborted;
}

/* Emits popup_opened with the target origin and path from the popup's request
 * (matched by the frame's popup id, else the opener's only pending request),
 * else CEF's main-frame URL. aux = browser id | url source << 24. */
static void emit_opened(cef_browser_t* browser, int opener_handle, int opener, int popup_id, int id) {
  static unsigned short buf[SHIM_POPUP_URL_CAP];
  cef_string_t target;
  cef_frame_t* frame;
  cef_string_userfree_t url = NULL;
  int n = shim_popup_request_take(opener, popup_id, buf);
  if (n >= 0) {
    shim_set_str(&target, buf, n);
    shim_emit_event(opener_handle, SHIM_EV_POPUP_OPENED, &target,
                    (id & 0xffffff) | ((popup_id >= 0 ? 1 : 2) << 24));
    return;
  }
  frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    url = frame->get_url(frame);
    frame->base.release(&frame->base);
  }
  shim_emit_event(opener_handle, SHIM_EV_POPUP_OPENED, url,
                  (id & 0xffffff) | ((url != NULL && url->length > 0 ? 3 : 0) << 24));
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
}

/* A Secure popup whose frame failed the capture gate: reported refused on the
 * opener (with its target from the request, when known), never opened. */
static void emit_withheld(int opener_handle, int opener, int popup_id) {
  static unsigned short buf[SHIM_POPUP_URL_CAP];
  cef_string_t target;
  int n = shim_popup_request_take(opener, popup_id, buf);
  if (n >= 0) shim_set_str(&target, buf, n);
  shim_emit_event(opener_handle, SHIM_EV_POPUP_REFUSED, n >= 0 ? &target : NULL,
                  SHIM_POPUP_REFUSED_CAPTURE_WITHHELD);
}

/* Returns 1 when browser is a popup that is now tracked. */
int shim_popup_after_created(cef_browser_t* browser) {
  cef_browser_host_t* host;
  int id, opener, popup_id = -1;
  if (browser == NULL || !browser->is_popup(browser)) return 0;
  host = browser->get_host(browser);
  opener = host != NULL ? host->get_opener_identifier(host) : -1;
  if (host != NULL) host->base.release(&host->base);
  shim_lifecycle_browser_t* entry=shim_lifecycle_find_browser(browser);
  if (entry && entry->kind == SHIM_CONTEXT_PRIVATE && entry->popup_id >= 0)
    return shim_private_popup_adopt(entry, browser);
  if(entry){opener=entry->opener_id;popup_id=entry->popup_id;}
  if (entry && entry->secure_devtools) return 1; /* its owned frame has its own show path */
  if (shim_popup_tab_adopt(browser, opener)) return 1; /* now a tab, not a popup */
  if(!entry) {
    // Never turn a missing admitted owner into a fake closed popup. The
    // process-level obligation blocks teardown and reports the lost reservation.
    shim_lifecycle_native_reservation_failed();
    return 1;
  }
  entry->popup_capacity_reserved=1;
  popup_t* p=&entry->popup;
  if(p->browser)return 1;
  id = browser->get_identifier(browser);
  browser->base.add_ref(&browser->base);
  p->key=entry->token; p->browser=browser; p->browser_id=id;
  p->opener_browser_id=opener;
  /* The popup owns its frame before anything can show it, so a capture loss
   * reported during the show finds this popup and its frame. */
  p->frame=shim_popup_frame_adopt(browser,p->opener_handle,opener,&popup_id);
  int shown=p->frame?shim_popup_frame_show(p->frame,browser,p->opener_handle):SHIM_POPUP_FRAME_SHOWN;
  if(shown==SHIM_POPUP_FRAME_FENCED){
    p->withheld=1;
    shim_popup_request_drop(opener,popup_id,0);
    int rc=shim_lifecycle_close(entry->token,shim_lifecycle_attempt,SHIM_LIFECYCLE_CLOSE_NEVER_SHOWN);
    if(rc<=0)shim_secure_surface_receipt("popup_window","secure_signed_out","close_failed",entry->profile,id,rc);
    return 1;
  }
  if(shown==SHIM_POPUP_FRAME_REFUSED){
    /* Never shown, so nothing to ask about leaving: retire it forcibly, no
     * beforeunload, and report it refused rather than opened. */
    p->withheld=1;p->closing=1;
    emit_withheld(p->opener_handle,opener,popup_id);
    int rc=shim_lifecycle_close(entry->token,shim_lifecycle_attempt,SHIM_LIFECYCLE_CLOSE_NEVER_SHOWN);
    if(rc<=0)shim_secure_surface_receipt("popup_window","capture_unprotected","close_failed",entry->profile,id,rc);
    return 1;
  }
  emit_opened(browser,p->opener_handle,opener,popup_id,id);
  return 1;
}

/* Closes popups opened by this browser, then forgets it if it is a popup. */
void shim_page_access_browser_closing(cef_browser_t* browser) {
  int id = browser->get_identifier(browser);
  shim_page_permission_browser_closed(id);
  shim_jsdialog_browser_closed(id);
  /* Pending descendants keep their exact reservation/URL/frame until CEF's
   * own abort or creation callback, including callbacks after this opener. */
  for(shim_lifecycle_browser_t* e=shim_lifecycle_browsers;e;e=e->next)
    if(e->opener_id==id && !e->created && !e->retired)e->close_on_created=1;
  uint64_t cursor=0;
  for(popup_t* child;(child=popup_next(cursor))!=NULL;) {
    cursor=child->key;
    if(child->opener_browser_id==id)close_popup(child,1);
  }
  popup_t* p = popup_find(id);
  if (p == NULL) return;
  popup_t closed=*p;
  memset(p,0,sizeof(*p)); /* Clear before any native/event reentry. */
  /* A withheld popup was reported refused and never opened: no close for it. */
  if(!closed.withheld)shim_emit_event(closed.opener_handle, SHIM_EV_POPUP_CLOSED, NULL, id);
  shim_popup_frame_release(closed.frame);
  shim_presentation_event(SHIM_PRESENTATION_POPUP_CLOSED, closed.opener_handle);
  closed.browser->base.release(&closed.browser->base);
}

void shim_popup_address(cef_browser_t* browser, const cef_string_t* url) {
  popup_t* p = popup_find(browser->get_identifier(browser));
  if (p != NULL) shim_emit_event(p->opener_handle, SHIM_EV_POPUP_ADDRESS, url, p->browser_id);
}

void shim_popup_title(cef_browser_t* browser, const cef_string_t* title) {
  popup_t* p = popup_find(browser->get_identifier(browser));
  if (p == NULL) return;
  int handle=p->opener_handle, id=p->browser_id;
  shim_popup_frame_title(p->frame, title);
  shim_emit_event(handle, SHIM_EV_POPUP_TITLE, title, id);
}

int shim_popup_tracked(int browser_id) { return popup_find(browser_id) != NULL; }

#if defined(_WIN32)
int shim_popup_capture_lost(int browser_id) {
  popup_t* p = popup_find(browser_id);
  if (p == NULL || p->withheld) return 0;
  shim_lifecycle_browser_t* entry = shim_lifecycle_find_browser(p->browser);
  if (entry == NULL) return 0;
  /* Also when an ordinary close is already waiting on Leave/Stay: the forced
   * close supersedes it (shim_lifecycle_close). */
  p->closing = 1;
  int rc=shim_lifecycle_close(entry->token, shim_lifecycle_attempt, SHIM_LIFECYCLE_CLOSE_CAPTURE_LOST);
  if(rc<=0)shim_secure_surface_receipt("popup_window","capture_lost","close_failed",entry->profile,browser_id,rc);
  return rc>0;
}
#endif

/* Shutdown: no popup may outlive the browser process's teardown. */
void shim_popup_close_all(void) {
  uint64_t cursor=0;
  for(popup_t* p;(p=popup_next(cursor))!=NULL;) {cursor=p->key;close_popup(p,1);}
}

/* The tab stays (final tab goes Home) but its popups close with it. Returns
 * how many popup closes were issued. CEF UI thread only. */
int shim_popup_close_for_opener(int handle) {
  int n = 0;
  if (handle <= 0) return 0;
  cef_browser_t* opener=shim_table_get(handle);
  int opener_id=opener?opener->get_identifier(opener):-1;
  for(shim_lifecycle_browser_t* e=shim_lifecycle_browsers;e;e=e->next)
    if(e->opener_id==opener_id && !e->created && !e->retired)e->close_on_created=1;
  uint64_t cursor=0;
  for(popup_t* p;(p=popup_next(cursor))!=NULL;) {
    cursor=p->key;
    if(p->opener_handle!=handle || p->closing)continue;
    close_popup(p,1);n++;
  }
  return n;
}

/* One popup window an app link left blank. 1 when its close was issued, 0
 * when it is not tracked or already closing. CEF UI thread only. */
int shim_popup_close_one(int browser_id) {
  popup_t* p = popup_find(browser_id);
  if (p == NULL || p->closing) return 0;
  close_popup(p, 1);
  return 1;
}

#if defined(_WIN32)
extern void goCefPopupWindowClose(int opener_handle, int browser_id, int outcome);

/* The operator closed a popup's frame (or CEF's teardown posted WM_CLOSE to
 * it). Returns 0 when no popup lives in it, so the frame destroys itself. */
int shim_popup_frame_close_requested(void* frame, int may_request) {
  uint64_t cursor=0;
  for(popup_t* p;(p=popup_next(cursor))!=NULL;) {
    cursor=p->key;
    if(p->frame!=frame)continue;
    int outcome = p->closing || !may_request ? 2 : 1;
    goCefPopupWindowClose(p->opener_handle, p->browser_id, outcome);
    if (outcome == 1) close_popup(p, 0); /* runs the page's beforeunload */
    return 1;
  }
  goCefPopupWindowClose(0, -1, 3);
  return 0;
}
#endif
