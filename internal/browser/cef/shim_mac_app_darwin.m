//go:build darwin

#import <AppKit/AppKit.h>
#import <CoreFoundation/CoreFoundation.h>
#include "shim_views_private.h"
#include "shim_presentation_mac.h"
#include "shim_mac_key_route.h"

/* CEF Views puts the shell and content in one native window. The active
 * content overlay, when present, owns physical input; otherwise the shell
 * BrowserView does. Do not guess when more than one overlay is visible. */
static int activeBrowserHandle(void) {
  int focused = shim_mac_content_focused();
  return focused != 0 ? focused : g_shell_handle;
}

/* The AppKit responder action is preferred. Some CEF Views native responders
 * do not implement paste:, although Chromium's focused frame can paste. This
 * is the same CEF edit command as the context menu, not synthetic DOM input. */
static int pasteFocusedCEFFrame(int* selectedHandle) {
  int handle = activeBrowserHandle();
  cef_browser_t* browser = shim_table_get(handle);
  cef_view_t* view;
  cef_frame_t* frame;
  int handled = 0;
  if (browser == NULL || handle <= 0 ||
      browser->get_focused_frame == NULL)
    return 0;
  if (shim_mac_content_is_handle(handle)) {
    if (shim_views_input_enabled(handle) != 1) return 0;
    view = NULL;
  } else {
    if (!shim_slot_get(handle)->view) return 0;
    view = &shim_slot_get(handle)->view->base;
  }
  if (view && (view->is_drawn == NULL || !view->is_drawn(view) ||
      view->is_enabled == NULL || !view->is_enabled(view))) return 0;
  frame = browser->get_focused_frame(browser);
  if (frame == NULL) return 0;
  if (frame->is_valid != NULL && frame->is_valid(frame) &&
      frame->is_focused != NULL && frame->is_focused(frame) &&
      frame->paste != NULL) {
    frame->paste(frame);
    handled = 1;
    if (selectedHandle != NULL) *selectedHandle = handle;
  }
  frame->base.release(&frame->base);
  return handled;
}

static BOOL cefWindowIsKey(NSApplication* app) {
  /* A page window keyed by a click is as good as the shell for paste. */
  if (shim_mac_page_window_is_key()) return YES;
  if (g_window == NULL || g_window->get_window_handle == NULL) return NO;
  /* CEF's macOS window handle is an NSView*, not an NSWindow*. */
  NSView* nativeView = (NSView*)g_window->get_window_handle(g_window);
  return nativeView != nil && [nativeView window] == [app keyWindow];
}

/* CefAppProtocol is Objective-C and CEF's C API does not expose its header.
 * These are the selectors CEF asks NSApp for when dispatching native events. */
@interface GormlinApplication : NSApplication <NSApplicationDelegate> {
  BOOL handlingSendEvent_;
  BOOL terminationRequested_;
}
- (BOOL)isHandlingSendEvent;
- (void)setHandlingSendEvent:(BOOL)value;
- (void)requestApplicationQuit;
- (void)completeApplicationQuit:(BOOL)success;
- (void)cancelTerminate:(id)sender;
- (void)tryToTerminateApplication:(id)sender;
@end

@implementation GormlinApplication
- (BOOL)isHandlingSendEvent { return handlingSendEvent_; }
- (void)setHandlingSendEvent:(BOOL)value { handlingSendEvent_ = value; }
- (void)requestApplicationQuit {
  if (terminationRequested_) return;
  terminationRequested_ = YES;
  NSLog(@"[gormlin cef mac app] termination requested source=appkit");
  goCefApplicationQuitRequested();
}
- (void)completeApplicationQuit:(BOOL)success {
  if (!terminationRequested_) return;
  if (!success) {
    NSLog(@"[gormlin cef mac app] termination completion failed; app remains active");
    terminationRequested_ = NO;
    return;
  }
  NSLog(@"[gormlin cef mac app] termination completion accepted");
  /* The owning main loop returns only after durable and native shutdown.
   * There is no AppKit deferred-termination loop to reply to. */
}
/* Chrome-style CEF sends this to NSApp when a page prompt (beforeunload
 * "Leave site?") cancels a quit it was asked to confirm. Without it the
 * unrecognized selector terminates the process. Reset the pending-quit state
 * so the app stays fully usable and a later quit starts a fresh request. */
- (void)cancelTerminate:(id)sender {
  (void)sender;
  BOOL was = terminationRequested_;
  terminationRequested_ = NO;
  NSLog(@"[gormlin cef mac app] termination cancelled by page prompt pending_quit_was=%d app remains active",
        was ? 1 : 0);
  goCefApplicationQuitCancelled(was ? 1 : 0);
}
/* Chromium asks NSApp to run its quit-confirmation path (beforeunload
 * handlers) first; Gormlin's ordered shutdown is that path, so this is the
 * same request as terminate:. */
- (void)tryToTerminateApplication:(id)sender {
  (void)sender;
  [self requestApplicationQuit];
}
- (void)sendEvent:(NSEvent*)event {
  if (shim_mac_content_blocks_event(event)) return;
  BOOL prior = handlingSendEvent_;
  handlingSendEvent_ = YES;
  if (!shim_mac_key_is_quit(event))
    shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_SEND_EVENT, 0);
  /* CEF's native browser view can consume the key-down before AppKit resolves
   * the Edit menu key equivalent. The menu item's paste: action itself works
   * when clicked, so route Command-V through the current responder chain at
   * the application boundary. This keeps clipboard access in CEF/the focused
   * native view and does not synthesize page JavaScript input. */
  if ([event type] == NSEventTypeKeyDown &&
      ([event modifierFlags] & NSEventModifierFlagCommand) != 0 &&
      ([event modifierFlags] & (NSEventModifierFlagControl |
                                NSEventModifierFlagOption |
                                NSEventModifierFlagShift)) == 0 &&
      [[[event charactersIgnoringModifiers] lowercaseString] isEqualToString:@"v"]) {
    BOOL handled = [self sendAction:@selector(paste:) to:nil from:nil];
    int browserHandle = 0;
    const char* route = handled ? "appkit_responder" : "unhandled";
    if (!handled && cefWindowIsKey(self)) {
      handled = pasteFocusedCEFFrame(&browserHandle) != 0;
      if (handled) route = "cef_focused_frame";
    }
    NSLog(@"[gormlin cef mac keyboard] command-v route=%s browser_handle=%d first_responder=%@",
          route, browserHandle,
          [[[[self keyWindow] firstResponder] class] description] ?: @"none");
    if (handled) {
      handlingSendEvent_ = prior;
      return;
    }
  }
  /* Same CEF consumption problem for Command-Q: the Quit menu item carries the
   * key equivalent and works when clicked, but a real Command-Q keypress never
   * reaches the menu while the browser view is first responder. Offer it to
   * the main menu here so terminate: runs Gormlin's ordered shutdown. The
   * early local monitor (shim_mac_key_route_darwin.m) normally acts first. */
  if (shim_mac_key_is_quit(event)) {
    BOOL handled = [[self mainMenu] performKeyEquivalent:event];
    shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_SEND_EVENT, handled ? 1 : 0);
    if (handled) {
      handlingSendEvent_ = prior;
      return;
    }
  }
  [super sendEvent:event];
  handlingSendEvent_ = prior;
}
/* The default implementation calls exit(0), skipping CefShutdown. Gormlin's
 * normal close path owns process teardown. */
- (void)accessibilitySetValue:(id)value forAttribute:(NSString*)attribute {
  if (([attribute isEqualToString:@"AXEnhancedUserInterface"] ||
       [attribute isEqualToString:@"AXManualAccessibility"]) && [value boolValue])
    shim_mac_accessibility_enable([attribute UTF8String]);
  [super accessibilitySetValue:value forAttribute:attribute];
}
- (void)terminate:(id)sender {
  (void)sender;
  /* CEF's macOS entry point redirects every orderly Quit here, including
   * Dock/Activity Monitor/logout requests. The default implementation plus
   * NSTerminateLater runs a nested AppKit event loop. That strands our
   * Go-owned CEF pump, so BeforeClose and native shutdown can never finish.
   * Request the ordered shutdown and RETURN to the owning pump instead. */
  [self requestApplicationQuit];
}
@end

/* AppKit routes Command-key equivalents through the main menu's responder
 * actions. CEF's native browser view handles cut/copy/paste/select-all when
 * those standard actions reach it; without an Edit menu, the mouse context
 * menu works but Command-V has no equivalent to dispatch. */
static void installGormlinMenu(void) {
  NSMenu* main = [[NSMenu alloc] initWithTitle:@"Gormlin"];
  NSMenu* app = [[NSMenu alloc] initWithTitle:@"Gormlin"];
  NSMenu* services = [[NSMenu alloc] initWithTitle:@"Services"];
  NSMenu* file = [[NSMenu alloc] initWithTitle:@"File"];
  NSMenu* edit = [[NSMenu alloc] initWithTitle:@"Edit"];
  NSMenu* window = [[NSMenu alloc] initWithTitle:@"Window"];

  [[main addItemWithTitle:@"Gormlin" action:nil keyEquivalent:@""] setSubmenu:app];
  [app addItemWithTitle:@"About Gormlin" action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
  [app addItem:[NSMenuItem separatorItem]];
  [[app addItemWithTitle:@"Services" action:nil keyEquivalent:@""] setSubmenu:services];
  [NSApp setServicesMenu:services];
  [app addItem:[NSMenuItem separatorItem]];
  [app addItemWithTitle:@"Hide Gormlin" action:@selector(hide:) keyEquivalent:@"h"];
  NSMenuItem* hideOthers = [app addItemWithTitle:@"Hide Others"
                                            action:@selector(hideOtherApplications:)
                                     keyEquivalent:@"h"];
  [hideOthers setKeyEquivalentModifierMask:NSEventModifierFlagCommand |
                                         NSEventModifierFlagOption];
  [app addItemWithTitle:@"Show All" action:@selector(unhideAllApplications:)
         keyEquivalent:@""];
  [app addItem:[NSMenuItem separatorItem]];
  [app addItemWithTitle:@"Quit Gormlin" action:@selector(terminate:) keyEquivalent:@"q"];

  [[main addItemWithTitle:@"File" action:nil keyEquivalent:@""] setSubmenu:file];
  [file addItemWithTitle:@"Close Window" action:@selector(performClose:) keyEquivalent:@"w"];

  [[main addItemWithTitle:@"Edit" action:nil keyEquivalent:@""] setSubmenu:edit];
  [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
  NSMenuItem* redo = [edit addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"z"];
  [redo setKeyEquivalentModifierMask:NSEventModifierFlagCommand | NSEventModifierFlagShift];
  [edit addItem:[NSMenuItem separatorItem]];
  [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
  [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
  [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
  [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];

  [[main addItemWithTitle:@"Window" action:nil keyEquivalent:@""] setSubmenu:window];
  [window addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
  [window addItemWithTitle:@"Zoom" action:@selector(performZoom:) keyEquivalent:@""];
  [NSApp setWindowsMenu:window];
  [NSApp setMainMenu:main];
#if !__has_feature(objc_arc)
  [window release];
  [edit release];
  [file release];
  [services release];
  [app release];
  [main release];
#endif
}

int shim_mac_app_init(void) {
  @autoreleasepool {
    [GormlinApplication sharedApplication];
    if (![NSApp isKindOfClass:[GormlinApplication class]]) return 0;
    GormlinApplication* app = (GormlinApplication*)NSApp;
    [NSApp setDelegate:app];
    installGormlinMenu();
    /* Before CEF initializes, so this monitor is offered key-downs first. */
    shim_mac_key_route_install();
    return [NSApp mainMenu] != nil ? 1 : 0;
  }
}

void shim_mac_app_termination_complete(int success) {
  @autoreleasepool {
    if (![NSThread isMainThread] ||
        ![NSApp isKindOfClass:[GormlinApplication class]]) return;
    [(GormlinApplication*)NSApp completeApplicationQuit:success != 0];
  }
}

void shim_mac_request_application_quit(void) {
  @autoreleasepool {
    if (![NSThread isMainThread] ||
        ![NSApp isKindOfClass:[GormlinApplication class]]) return;
    [(GormlinApplication*)NSApp requestApplicationQuit];
  }
}

void shim_mac_app_activate(void) {
  @autoreleasepool {
    [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    [NSApp finishLaunching];
    [NSApp activateIgnoringOtherApps:YES];
  }
}

void shim_mac_pump_events(void) {
  @autoreleasepool {
    /* CEF's external pump invokes CefDoMessageLoopWork separately. Keep Cocoa
     * responsive, including window input and tracking-mode callbacks. */
    CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.001, true);
    for (int i = 0; i < 32; ++i) {
      NSEvent* event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                        untilDate:[NSDate dateWithTimeIntervalSinceNow:0]
                                           inMode:NSDefaultRunLoopMode
                                          dequeue:YES];
      if (event == nil) break;
      /* Command key-downs have been seen to vanish before sendEvent: while
       * CEF content has focus. Report every key-down this pump dequeues and
       * act on Command-Q here, at the source, before dispatch. */
      if ([event type] == NSEventTypeKeyDown) {
        BOOL quit = shim_mac_key_is_quit(event);
        shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_PUMP_DEQUEUE, quit ? 1 : 0);
        if (quit) {
          shim_mac_request_application_quit();
          continue;
        }
      }
      [NSApp sendEvent:event];
    }
    [NSApp updateWindows];
  }
}
