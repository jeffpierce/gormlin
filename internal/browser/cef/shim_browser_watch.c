//go:build windows

/* Closed-browser watch: is a closed tab's CefBrowser actually freed?
 * (gormlin_bugs:591: every closed page's browser stayed referenced because
 * CEF callbacks kept the reference CEF hands each of them.)
 *
 * CEF has no destruction callback for a browser, and the only safe question
 * is has_one_ref on a reference of our own. So shim_table_free hands the
 * slot's own reference here instead of releasing it at once, and every tick
 * asks has_one_ref: true means CEF and every callback have let go, and the
 * release below is the one that frees the browser (Go: DEBUG
 * cef.browser.freed_after_close). Still shared after WATCH_WARN_MS means a
 * reference somebody was handed was never released; the watch drops its own
 * anyway (Go: WARN cef.browser.closed_still_referenced). Holding this one
 * reference delays the free by at most one host-loop tick.
 * After the shutdown flush nothing ticks the watch again, so a browser handed
 * in then is settled at once (FREED_AT_SHUTDOWN / RELEASED_AT_SHUTDOWN), never
 * stored. Every browser that enters is released exactly once, by settle.
 * UI thread only: shim_table_free, the host loop's tick, and shutdown. */
#include "shim_internal.h"
#include "shim_browser_watch.h"

extern void goCefBrowserWatch(int handle, int browser_id, int outcome,
    unsigned long long elapsed_ms, unsigned long long freed,
    unsigned long long still_referenced);

enum { WATCH_SLOTS = 64, WATCH_RECENT = 32, WATCH_WARN_MS = 10000 };
/* Outcomes reported to Go; 1..4 are also shim_browser_watch_outcome's. */
enum { WATCHING = 1, FREED = 2, STILL_REFERENCED = 3, RELEASED_AT_SHUTDOWN = 4,
       FREED_AT_SHUTDOWN = 5, WATCH_FULL = 6 };

typedef struct {
  cef_browser_t* browser;
  int handle, browser_id;
  ULONGLONG closed_at;
} watched_t;

static watched_t g_watched[WATCH_SLOTS];
static int g_watching;
static int g_flushed; /* shutdown flush has begun: nothing is stored from here on */
static struct { int handle, outcome; } g_recent[WATCH_RECENT];
static int g_recent_next;
static unsigned long long g_freed, g_still_referenced;

static void remember(int handle, int outcome) {
  for (int i = 0; i < WATCH_RECENT; i++) {
    if (g_recent[i].handle == handle) {
      g_recent[i].outcome = outcome;
      return;
    }
  }
  g_recent[g_recent_next].handle = handle;
  g_recent[g_recent_next].outcome = outcome;
  g_recent_next = (g_recent_next + 1) % WATCH_RECENT;
}

/* Drops the watch's reference and reports why. */
static void settle(watched_t* w, int outcome, ULONGLONG now) {
  watched_t done = *w;
  memset(w, 0, sizeof(*w));
  g_watching--;
  int freed = outcome == FREED || outcome == FREED_AT_SHUTDOWN;
  if (freed) g_freed++;
  else if (outcome != WATCH_FULL) g_still_referenced++;
  if (outcome != WATCH_FULL) remember(done.handle, freed ? FREED : outcome);
  /* May run CEF's browser destructor now: nothing here touches `w` after. */
  done.browser->base.release(&done.browser->base);
  goCefBrowserWatch(done.handle, done.browser_id, outcome, now - done.closed_at,
                    g_freed, g_still_referenced);
}

void shim_browser_watch_closed(int handle, int browser_id, cef_browser_t* browser) {
  if (browser == NULL) return;
  if (g_flushed) {
    /* No tick will ever come: a stored entry would be held through cef_shutdown. */
    cef_base_ref_counted_t* base = &browser->base;
    int one_ref = base->has_one_ref(base);
    watched_t late = {browser, handle, browser_id, GetTickCount64()};
    g_watching++;
    settle(&late, one_ref ? FREED_AT_SHUTDOWN : RELEASED_AT_SHUTDOWN, late.closed_at);
    return;
  }
  for (int i = 0; i < WATCH_SLOTS; i++) {
    if (g_watched[i].browser != NULL) continue;
    g_watched[i].browser = browser;
    g_watched[i].handle = handle;
    g_watched[i].browser_id = browser_id;
    g_watched[i].closed_at = GetTickCount64();
    g_watching++;
    remember(handle, WATCHING);
    return;
  }
  watched_t unwatched = {browser, handle, browser_id, GetTickCount64()};
  g_watching++;
  settle(&unwatched, WATCH_FULL, unwatched.closed_at);
}

void shim_browser_watch_tick(void) {
  if (g_watching <= 0) return;
  ULONGLONG now = GetTickCount64();
  for (int i = 0; i < WATCH_SLOTS; i++) {
    watched_t* w = &g_watched[i];
    if (w->browser == NULL) continue;
    cef_base_ref_counted_t* base = &w->browser->base;
    if (base->has_one_ref(base)) settle(w, FREED, now);
    else if (now - w->closed_at >= WATCH_WARN_MS) settle(w, STILL_REFERENCED, now);
  }
}

void shim_browser_watch_flush(void) {
  ULONGLONG now = GetTickCount64();
  g_flushed = 1; /* entries a settle's release adds are settled by closed(), not stored */
  /* A settle may run CEF's destructor, which can re-enter shim_table_free; rescan
   * until a whole pass settles nothing. Ends: nothing is stored once g_flushed. */
  for (int settled = 1; settled > 0 && g_watching > 0;) {
    settled = 0;
    for (int i = 0; i < WATCH_SLOTS; i++) {
      watched_t* w = &g_watched[i];
      if (w->browser == NULL) continue;
      cef_base_ref_counted_t* base = &w->browser->base;
      settle(w, base->has_one_ref(base) ? FREED_AT_SHUTDOWN : RELEASED_AT_SHUTDOWN, now);
      settled++;
    }
  }
}

int shim_browser_watch_outcome(int handle) {
  for (int i = 0; i < WATCH_RECENT; i++)
    if (g_recent[i].handle == handle && handle != 0) return g_recent[i].outcome;
  return 0;
}
