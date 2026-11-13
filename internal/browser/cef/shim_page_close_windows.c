//go:build windows

#include "shim_internal.h"
#include "shim_views_private.h"
#include "shim_content_close_windows.h"

/* Closing a page tab asks its page first, as Chrome does. close_browser(0) lets
 * CEF run the page's beforeunload, which may ask the person (Leave this page?)
 * through shim_jsdialog.c; Stay keeps the tab and its window exactly as they
 * were. The page window stays in the shell while the page asks.
 *
 * Page tabs are Chrome style, so CEF calls no do_close for them: once a page is
 * ready to be closed (no prompt, Leave, or window.close()) CEF sends WM_CLOSE
 * to the page window's root, which is the shell. The shell hands that WM_CLOSE
 * here first (shim_content_close_absorb_shell): the ready page's window is
 * moved under the close sink and destroyed on the next owner-thread turn, and
 * the WM_CLOSE is absorbed so it never closes the shell. Destroying the page
 * window is what completes CEF's close and brings BeforeClose.
 *
 * Quitting asks every page tab the same way before the shell may close: the
 * shell's can_close holds while a page tab lives, the last page tab to close
 * closes the shell again, and Stay on any page cancels the quit. */

extern void goCefPageCloseObservation(int event, int handle, int detail, unsigned int win32_error);

enum {
  EV_ASKED = 1, EV_ASK_NO_BROWSER = 2, EV_READY = 3, EV_DESTROY_POST_FAILED = 4,
  EV_WINDOW_DESTROYED = 5, EV_QUIT_DEFERRED = 6, EV_QUIT_ACCEPTED = 7, EV_QUIT_CANCELLED = 8,
  EV_QUIT_PROMPT = 9, EV_QUIT_RESUME_POSTED = 10, EV_QUIT_RESUME_FAILED = 11, EV_QUIT_RESUMED = 12,
  EV_WATCH_FAILED = 13, EV_CLOSED_BEFORE_READY = 14
};

#define WM_PAGE_CLOSE_DESTROY (WM_APP + 0x51)
#define WM_PAGE_CLOSE_RESUME_QUIT (WM_APP + 0x52)
#define ASK_MAX 64
#define ASK_TIMER_ID 0x5167
#define ASK_TIMER_MS 100

static int g_quit_pending; /* the shell's close waits on the page tabs */
static int g_quit_authorized; /* the host itself is closing the shell */
static int g_resume_posted;
/* Page tabs asked to close whose page has not agreed yet. CEF's readiness is
 * read for them on a short owner-thread timer as well as when the shell gets
 * WM_CLOSE, so a page that agrees closes whichever way CEF reports it. */
static int g_asked[ASK_MAX];
static int g_timer_on;

/* A windowed page tab whose browser is still live (not retiring). */
static int live_page_tab(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  return slot != NULL && !slot->retiring && slot->browser != NULL && slot->view == NULL &&
         shim_kind_is_page(slot->context_kind);
}

static int page_tab_count(void) {
  int count = 0;
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle))
    if (live_page_tab(handle)) ++count;
  return count;
}

/* The page window, and whether CEF says the page is ready to be closed. */
static HWND page_window(int handle, int* ready) {
  shim_slot_t* slot = shim_slot_get(handle);
  cef_browser_host_t* host;
  HWND hwnd;
  if (ready != NULL) *ready = 0;
  if (slot == NULL || slot->browser == NULL) return NULL;
  host = slot->browser->get_host(slot->browser);
  if (host == NULL) return NULL;
  hwnd = (HWND)host->get_window_handle(host);
  if (ready != NULL) *ready = host->is_ready_to_be_closed(host) != 0;
  host->base.release(&host->base);
  return hwnd;
}

static void asked_remove(int handle) {
  for (int i = 0; i < ASK_MAX; i++)
    if (g_asked[i] == handle) g_asked[i] = 0;
}

static int asked_add(int handle) {
  int free_slot = -1;
  for (int i = 0; i < ASK_MAX; i++) {
    if (g_asked[i] == handle) return 1;
    if (g_asked[i] == 0 && free_slot < 0) free_slot = i;
  }
  if (free_slot < 0) return 0;
  g_asked[free_slot] = handle;
  return 1;
}

static int asked_any(void) {
  for (int i = 0; i < ASK_MAX; i++)
    if (g_asked[i] != 0) return 1;
  return 0;
}

/* The page agreed: its window leaves the shell (its teardown WM_CLOSE then
 * reaches the sink) and is destroyed on the next owner-thread turn, outside
 * whatever CEF or window call noticed it. */
static void finish_page_close(int handle, HWND hwnd, int event, int at_shell_notice) {
  unsigned int err = 0;
  HWND sink, shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  int in_shell = hwnd != NULL && IsWindow(hwnd) && shell != NULL && GetAncestor(hwnd, GA_ROOT) == shell;
  int detached = shim_content_close_detach(handle, hwnd, &err);
  if (in_shell && !at_shell_notice) shim_content_close_left_shell(handle);
  asked_remove(handle);
  shim_owner_forget(handle);
  goCefPageCloseObservation(event, handle, detached, err);
  if (hwnd == NULL || !IsWindow(hwnd)) return; /* already gone: CEF finishes on its own */
  sink = shim_content_close_sink();
  SetLastError(0);
  if (sink == NULL || !PostMessageW(sink, WM_PAGE_CLOSE_DESTROY, (WPARAM)handle, (LPARAM)hwnd))
    goCefPageCloseObservation(EV_DESTROY_POST_FAILED, handle, 0, GetLastError());
}

/* Finishes handle's close when CEF says its page is ready to be closed.
 * at_shell_notice: the shell's WM_CLOSE being handled is that page's notice. */
static int finish_if_ready(int handle, int at_shell_notice) {
  int ready = 0;
  HWND hwnd;
  if (!live_page_tab(handle) || shim_slot_get(handle)->close_detached) {
    asked_remove(handle); /* gone or already finishing */
    return 0;
  }
  hwnd = page_window(handle, &ready);
  if (!ready) return 0;
  finish_page_close(handle, hwnd, EV_READY, at_shell_notice);
  return 1;
}

static void watch_asked(void) {
  HWND sink;
  if (g_timer_on || !asked_any()) return;
  sink = shim_content_close_sink();
  SetLastError(0);
  if (sink != NULL && SetTimer(sink, ASK_TIMER_ID, ASK_TIMER_MS, NULL) != 0) {
    g_timer_on = 1;
    return;
  }
  goCefPageCloseObservation(EV_WATCH_FAILED, 0, 0, GetLastError());
}

static void asked_tick(HWND sink) {
  for (int i = 0; i < ASK_MAX; i++)
    if (g_asked[i] != 0) (void)finish_if_ready(g_asked[i], 0);
  if (asked_any()) return;
  KillTimer(sink, ASK_TIMER_ID);
  g_timer_on = 0;
}

/* 1 asked, 0 no such browser, -1 refused (a non-page browser's forced close). */
int shim_close_ask(int handle) {
  cef_browser_t* browser;
  cef_browser_host_t* host;
  if (shim_views_is_handle(handle)) { /* the shell and other Views browsers keep their close */
    shim_views_request_close(handle);
    return 1;
  }
  if (!live_page_tab(handle)) return shim_close_checked(handle, NULL);
  browser = shim_table_get(handle);
  host = browser != NULL ? browser->get_host(browser) : NULL;
  if (host == NULL) {
    goCefPageCloseObservation(EV_ASK_NO_BROWSER, handle, 0, 0);
    return 0;
  }
  host->close_browser(host, 0);
  host->base.release(&host->base);
  goCefPageCloseObservation(EV_ASKED, handle, g_quit_pending, 0);
  if (finish_if_ready(handle, 0)) return 1; /* no beforeunload to run: it closes now */
  if (!asked_add(handle)) goCefPageCloseObservation(EV_WATCH_FAILED, handle, ASK_MAX, 0);
  watch_asked();
  return 1;
}

int shim_page_close_ready(void) {
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle))
    if (finish_if_ready(handle, 1)) return handle;
  return 0;
}

static void ask_page_tabs(void) {
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle))
    if (live_page_tab(handle)) (void)shim_close_ask(handle);
}

static void resume_quit(void) {
  int detail = 0;
  g_resume_posted = 0;
  if (!g_quit_pending) detail = 1;                 /* Stay cancelled it meanwhile */
  else if (page_tab_count() != 0) detail = 2;      /* a page tab opened meanwhile */
  else if (g_window == NULL || g_window->is_closed(g_window)) detail = 3;
  goCefPageCloseObservation(EV_QUIT_RESUMED, 0, detail, 0);
  if (detail == 2) ask_page_tabs();               /* the quit waits on that one too */
  if (detail == 0) g_window->close(g_window);     /* can_close now finds no page tab */
}

int shim_page_close_message(HWND sink, UINT message, WPARAM wparam, LPARAM lparam) {
  if (message == WM_TIMER && wparam == ASK_TIMER_ID) {
    asked_tick(sink);
    return 1;
  }
  if (message == WM_PAGE_CLOSE_DESTROY) {
    /* Only the window that is still this handle's page, or one rooted at the
     * sink (only closing pages are): once a browser is gone its HWND value may
     * have been reused by another window. */
    HWND hwnd = (HWND)lparam;
    int live = hwnd != NULL && IsWindow(hwnd) &&
               (page_window((int)wparam, NULL) == hwnd || GetAncestor(hwnd, GA_ROOT) == sink);
    if (live) DestroyWindow(hwnd);
    goCefPageCloseObservation(EV_WINDOW_DESTROYED, (int)wparam, live, 0);
    return 1;
  }
  if (message == WM_PAGE_CLOSE_RESUME_QUIT) {
    resume_quit();
    return 1;
  }
  return 0;
}

/* The host's own ordered close of the shell (shutdown) asks no page: it closes
 * the pages itself and must not wait on a prompt. */
void shim_quit_authorize(void) { g_quit_authorized = 1; }

int shim_quit_can_close(void) {
  int count = page_tab_count();
  if (count == 0 || g_quit_authorized) {
    goCefPageCloseObservation(EV_QUIT_ACCEPTED, 0, g_quit_authorized ? 2 : g_quit_pending, 0);
    g_quit_pending = 0;
    return 1;
  }
  g_quit_pending = 1;
  goCefPageCloseObservation(EV_QUIT_DEFERRED, 0, count, 0);
  ask_page_tabs();
  return 0;
}

/* A page tab's browser is closing (its slot is retiring, BeforeClose). An asked
 * page that CEF closed before its readiness was seen still has its window in
 * the shell: it is taken off and destroyed here, before the teardown
 * expectation is recorded. The last page tab to go resumes a waiting quit. */
void shim_page_close_retiring(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  int asked = 0;
  HWND sink;
  for (int i = 0; i < ASK_MAX; i++) asked = asked || g_asked[i] == handle;
  if (asked && slot != NULL && !slot->close_detached)
    finish_page_close(handle, page_window(handle, NULL), EV_CLOSED_BEFORE_READY, 0);
  asked_remove(handle);
  if (!g_quit_pending || g_resume_posted || page_tab_count() != 0) return;
  sink = shim_content_close_sink();
  SetLastError(0);
  if (sink != NULL && PostMessageW(sink, WM_PAGE_CLOSE_RESUME_QUIT, 0, 0)) {
    g_resume_posted = 1;
    goCefPageCloseObservation(EV_QUIT_RESUME_POSTED, 0, 0, 0);
    return;
  }
  g_quit_pending = 0; /* nothing would close the shell: the person can quit again */
  goCefPageCloseObservation(EV_QUIT_RESUME_FAILED, 0, 0, GetLastError());
}

void shim_page_close_prompt_raised(int handle) {
  if (g_quit_pending) goCefPageCloseObservation(EV_QUIT_PROMPT, handle, 0, 0);
}

void shim_page_close_declined(int handle) {
  asked_remove(handle); /* Stay: the page is not closing any more */
  if (!g_quit_pending) return;
  g_quit_pending = 0;
  goCefPageCloseObservation(EV_QUIT_CANCELLED, handle, page_tab_count(), 0);
}
