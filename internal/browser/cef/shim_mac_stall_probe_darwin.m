//go:build darwin

#import <AppKit/AppKit.h>

/* Main-thread stall attribution (mainthread_watch_darwin.go). An NSMenu
 * tracking loop - the menu bar, a context menu, or Chromium's native <select>
 * popup - runs nested inside whatever main-thread stage opened it and blocks
 * the pump until the menu closes. AppKit posts these notifications on the main
 * thread, so only the main thread writes the counters; the Go watchdog reads
 * them from its own thread with atomic loads. */
static int g_menu_tracking_depth = 0;
static int g_menu_tracking_sessions = 0;
static id g_menu_begin_observer = nil;
static id g_menu_end_observer = nil;

int shim_mac_stall_probe_install(void) {
  @autoreleasepool {
    if (![NSThread isMainThread]) return 0;
    if (g_menu_begin_observer != nil) return 1;
    NSNotificationCenter* center = [NSNotificationCenter defaultCenter];
    g_menu_begin_observer = [center
        addObserverForName:NSMenuDidBeginTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification* note) {
                  (void)note;
                  __atomic_add_fetch(&g_menu_tracking_sessions, 1, __ATOMIC_RELAXED);
                  __atomic_add_fetch(&g_menu_tracking_depth, 1, __ATOMIC_RELAXED);
                }];
    g_menu_end_observer = [center
        addObserverForName:NSMenuDidEndTrackingNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification* note) {
                  (void)note;
                  if (__atomic_load_n(&g_menu_tracking_depth, __ATOMIC_RELAXED) > 0)
                    __atomic_sub_fetch(&g_menu_tracking_depth, 1, __ATOMIC_RELAXED);
                }];
#if !__has_feature(objc_arc)
    /* Held for the process lifetime; the center also holds its registration. */
    [g_menu_begin_observer retain];
    [g_menu_end_observer retain];
#endif
    return g_menu_begin_observer != nil && g_menu_end_observer != nil ? 1 : 0;
  }
}

int shim_mac_menu_tracking_depth(void) {
  return __atomic_load_n(&g_menu_tracking_depth, __ATOMIC_RELAXED);
}

int shim_mac_menu_tracking_sessions(void) {
  return __atomic_load_n(&g_menu_tracking_sessions, __ATOMIC_RELAXED);
}
