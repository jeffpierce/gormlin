//go:build darwin

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>
#include <stdio.h>
#include <string.h>

/* Dock state receipts (app_receipts_darwin.go, cef.mac.app.<action>). A Dock
 * icon bounces while Launch Services has not seen the launch finish, or for an
 * attention request (critical: until Gormlin is activated; informational:
 * once). Both are reported here so a bounce names its cause in the log:
 * launch_state after finishLaunching and again 2 s later, attention_requested
 * / attention_cancelled with the calling modules, activation at DEBUG. */
extern void goCefMacAppReceipt(char* action, char* detail);
extern int goCefBrowserDebugEnabled(void);

/* "AppKit>Chromium Embedded Framework>gormlin": the modules that asked, in
 * call order from the request outward, consecutive repeats folded. Module
 * names only: symbols in the framework are not exported. */
static void callers(char* out, size_t n) {
  NSArray<NSString*>* frames = [NSThread callStackSymbols];
  size_t used = 0;
  char last[64] = "";
  out[0] = 0;
  for (NSUInteger i = 2; i < [frames count] && i < 24 && used < n - 64; ++i) {
    NSArray* parts = [[frames objectAtIndex:i] componentsSeparatedByCharactersInSet:
        [NSCharacterSet whitespaceCharacterSet]];
    NSMutableArray* words = [NSMutableArray array];
    for (NSString* p in parts) if ([p length]) [words addObject:p];
    if ([words count] < 3) continue;
    /* "<index> <module words...> 0x<address> <symbol>": the module ends at the address. */
    NSMutableString* module = [NSMutableString string];
    for (NSUInteger w = 1; w < [words count] && ![[words objectAtIndex:w] hasPrefix:@"0x"]; ++w)
      [module appendFormat:@"%@%@", [module length] ? @" " : @"", [words objectAtIndex:w]];
    const char* m = [module UTF8String];
    if (!m || strcmp(m, last) == 0) continue;
    snprintf(last, sizeof(last), "%s", m);
    int k = snprintf(out + used, n - used, "%s%s", used ? ">" : "", m);
    if (k > 0) used += (size_t)k;
  }
}

static long key_window_number(void) {
  NSWindow* key = [NSApp keyWindow];
  return key ? (long)[key windowNumber] : 0;
}

void shim_mac_attention_report(int requested, int critical, int active, long request) {
  char who[400], d[640];
  callers(who, sizeof(who));
  if (requested)
    snprintf(d, sizeof(d), "type=%s request=%ld app_active=%d key_window=%ld effect=%s callers=%s",
             critical ? "critical" : "informational", request, active, key_window_number(),
             active ? "none_app_already_active"
                    : critical ? "dock_bounces_until_gormlin_is_activated" : "dock_bounces_once",
             who);
  else
    snprintf(d, sizeof(d), "request=%ld app_active=%d callers=%s", request, active, who);
  goCefMacAppReceipt((char*)(requested ? "attention_requested" : "attention_cancelled"), d);
}

static void activation_note(NSNotification* note, int active) {
  (void)note;
  if (!goCefBrowserDebugEnabled()) return;
  char d[120];
  snprintf(d, sizeof(d), "debug: active=%d key_window=%ld", active, key_window_number());
  goCefMacAppReceipt((char*)"activation", d);
}

static void report(const char* when) {
  NSRunningApplication* me = [NSRunningApplication currentApplication];
  int visible = 0;
  for (NSWindow* w in [NSApp windows]) if ([w isVisible]) ++visible;
  char d[300];
  snprintf(d, sizeof(d), "%swhen=%s finished_launching=%d active=%d activation_policy=%ld"
           " visible_windows=%d bundle_identifier=%s",
           [me isFinishedLaunching] ? "" : "warn: ", when, [me isFinishedLaunching] ? 1 : 0,
           [NSApp isActive] ? 1 : 0, (long)[NSApp activationPolicy], visible,
           [[[NSBundle mainBundle] bundleIdentifier] UTF8String] ?: "none");
  goCefMacAppReceipt((char*)"launch_state", d);
}

void shim_mac_launch_state_report(const char* when) {
  static id became, resigned;
  if (![NSThread isMainThread]) return;
  report(when);
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
    report("settled_2s");
  });
  if (became) return;
  NSNotificationCenter* center = [NSNotificationCenter defaultCenter];
  became = [[center addObserverForName:NSApplicationDidBecomeActiveNotification object:nil
                                 queue:nil usingBlock:^(NSNotification* n) { activation_note(n, 1); }] retain];
  resigned = [[center addObserverForName:NSApplicationDidResignActiveNotification object:nil
                                   queue:nil usingBlock:^(NSNotification* n) { activation_note(n, 0); }] retain];
}
